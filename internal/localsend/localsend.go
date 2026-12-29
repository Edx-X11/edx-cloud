// Package localsend lets EDX Drive also swap files with the LocalSend app, by its open protocol (v2.1). It's a bridge,
// and can be switched off: EDX Drives use the nearby package between themselves.
//
// LocalSend senders don't prove who they are, so nothing that arrives this way can come from a trusted device.
package localsend

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// Port is LocalSend's own, for both finding devices and sending.
const (
	Port   = 53317
	group  = "224.0.0.167"
	prefix = "localsend:"
)

type info struct {
	Alias       string `json:"alias"`
	Version     string `json:"version"`
	Model       string `json:"deviceModel,omitempty"`
	Type        string `json:"deviceType,omitempty"`
	Fingerprint string `json:"fingerprint"`
	Port        int    `json:"port,omitempty"`
	Protocol    string `json:"protocol,omitempty"`
	Download    bool   `json:"download"`
	Announce    bool   `json:"announce,omitempty"`
}

type file struct {
	ID      string `json:"id"`
	Name    string `json:"fileName"`
	Size    int64  `json:"size"`
	Type    string `json:"fileType"`
	Preview string `json:"preview,omitempty"`
}

type peer struct {
	info
	ip   string
	seen time.Time
}

type session struct {
	id, ip string
	files  map[string]file
	tokens map[string]string
	left   map[string]bool
	used   time.Time
	cancel context.CancelFunc
}

// Service is this device, as LocalSend sees it.
type Service struct {
	hooks  nearby.Hooks
	cert   tls.Certificate
	finger string
	port   int

	mu      sync.Mutex
	peers   map[string]peer
	session *session
	wrong   map[string]int
}

func fingerprint(cert []byte) string {
	h := sha256.Sum256(cert)
	return strings.ToUpper(hex.EncodeToString(h[:]))
}

// New makes the service. It does nothing until [Service.Run].
func New(cert tls.Certificate, h nearby.Hooks) *Service {
	return &Service{hooks: h, cert: cert, finger: fingerprint(cert.Certificate[0]), port: Port, peers: map[string]peer{}, wrong: map[string]int{}}
}

func (s *Service) info(announce bool) info {
	c := s.hooks.Card()
	kind := "desktop"
	if c.Kind == "phone" {
		kind = "mobile"
	}
	return info{Alias: c.Name, Version: "2.1", Model: c.System, Type: kind, Fingerprint: s.finger, Port: s.port, Protocol: "https", Announce: announce}
}

// Run listens and announces until the context ends. It fails if the port is taken: the LocalSend app itself is
// probably open.
func (s *Service) Run(ctx context.Context) error {
	l, err := net.Listen("tcp4", ":"+strconv.Itoa(s.port))
	if err != nil {
		return err
	}
	srv := &http.Server{Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: time.Minute, ErrorLog: log.New(io.Discard, "", 0),
		TLSConfig: &tls.Config{Certificates: []tls.Certificate{s.cert}, MinVersion: tls.VersionTLS12}}
	go srv.ServeTLS(l, "", "")
	conns := nearby.Listen(net.JoinHostPort(group, strconv.Itoa(s.port)))
	for _, c := range conns {
		go s.hear(ctx, c)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
		srv.Close()
	}()
	for {
		s.Announce()
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(30 * time.Second):
		}
	}
}

// Announce says hello on every network; devices that hear it answer.
func (s *Service) Announce() { s.shout(s.info(true)) }

func (s *Service) shout(i info) {
	if s.hooks.On() {
		b, _ := json.Marshal(i)
		nearby.Shout(net.JoinHostPort(group, strconv.Itoa(s.port)), b)
	}
}

func (s *Service) hear(ctx context.Context, c *net.UDPConn) {
	b := make([]byte, 8192)
	for ctx.Err() == nil {
		n, from, err := c.ReadFromUDP(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var i info
		if json.Unmarshal(b[:n], &i) != nil || i.Fingerprint == "" || i.Fingerprint == s.finger {
			continue
		}
		p := s.met(i, from.IP.String())
		if i.Announce && s.hooks.On() {
			go func() {
				c, stop := context.WithTimeout(ctx, 4*time.Second)
				defer stop()
				if s.register(c, p) != nil {
					s.shout(s.info(false))
				}
			}()
		}
	}
}

func (s *Service) met(i info, ip string) peer {
	if i.Port <= 0 || i.Port > 65535 {
		i.Port = Port
	}
	if i.Protocol != "http" {
		i.Protocol = "https"
	}
	p := peer{i, ip, time.Now()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.peers[i.Fingerprint]; known || len(s.peers) < 500 {
		s.peers[i.Fingerprint] = p
	}
	return p
}

// Devices lists those heard from in the last few minutes.
func (s *Service) Devices() []nearby.Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []nearby.Device{}
	for k, p := range s.peers {
		if time.Since(p.seen) > 3*time.Minute {
			delete(s.peers, k)
			continue
		}
		kind := "computer"
		if p.Type == "mobile" {
			kind = "phone"
		}
		out = append(out, nearby.Device{Card: nearby.Tidy(nearby.Card{ID: prefix + k, Name: p.Alias, System: p.Model, Kind: kind, Port: p.Port}), IP: p.ip, Seen: p.seen, Via: "LocalSend"})
	}
	return out
}

// Is says whether a device was found this way.
func Is(id string) bool { return strings.HasPrefix(id, prefix) }

// Knock asks one address whether LocalSend is there.
func (s *Service) Knock(ctx context.Context, ip string) error {
	return s.register(ctx, peer{info: info{Port: Port, Protocol: "https"}, ip: ip})
}

// ------------------------------------------------------------------------------------------- receiving

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, why string) {
	reply(w, code, map[string]string{"message": why})
}

func remote(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func token() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// Handler answers LocalSend's requests, from the local network only.
func (s *Service) Handler() http.Handler {
	m := http.NewServeMux()
	tell := func(w http.ResponseWriter, r *http.Request) { reply(w, 200, s.info(false)) }
	register := func(w http.ResponseWriter, r *http.Request) {
		var i info
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&i) == nil && i.Fingerprint != "" && i.Fingerprint != s.finger {
			s.met(i, remote(r))
		}
		tell(w, r)
	}
	for _, v := range []string{"v1", "v2"} {
		m.HandleFunc("GET /api/localsend/"+v+"/info", tell)
		m.HandleFunc("POST /api/localsend/"+v+"/register", register)
	}
	m.HandleFunc("POST /api/localsend/v2/prepare-upload", s.prepare)
	m.HandleFunc("POST /api/localsend/v2/upload", s.upload)
	m.HandleFunc("POST /api/localsend/v2/cancel", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		ses := s.session
		if ses == nil || ses.ip != remote(r) || ses.tokens != nil && r.FormValue("sessionId") != ses.id {
			ses = nil
		}
		s.mu.Unlock()
		if ses != nil {
			s.end(ses, errors.New("the sender stopped"))
		}
		w.WriteHeader(200)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip, err := netip.ParseAddrPort(r.RemoteAddr)
		if err != nil || !nearby.Local(ip.Addr()) || !s.hooks.On() {
			refuse(w, 403, "Receiving is switched off")
			return
		}
		m.ServeHTTP(w, r)
	})
}

func (s *Service) pin(w http.ResponseWriter, r *http.Request) bool {
	pin, ip := s.hooks.PIN(), remote(r)
	if pin == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.wrong[ip] >= 5 {
		refuse(w, 429, "Too many wrong PINs")
		return false
	}
	given := r.URL.Query().Get("pin")
	if subtle.ConstantTimeCompare([]byte(given), []byte(pin)) == 1 {
		return true
	}
	if given != "" {
		if s.wrong[ip]++; s.wrong[ip] == 1 {
			time.AfterFunc(10*time.Minute, func() { s.mu.Lock(); delete(s.wrong, ip); s.mu.Unlock() })
		}
	}
	refuse(w, 401, "PIN needed")
	return false
}

func (s *Service) prepare(w http.ResponseWriter, r *http.Request) {
	if !s.pin(w, r) {
		return
	}
	var in struct {
		Info  info            `json:"info"`
		Files map[string]file `json:"files"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<20)).Decode(&in); err != nil || len(in.Files) == 0 {
		refuse(w, 400, "That isn't a list of files")
		return
	}
	o := nearby.Offer{From: nearby.Tidy(nearby.Card{Name: in.Info.Alias, System: in.Info.Model})}
	for id, f := range in.Files {
		f.ID, f.Name = id, nearby.Clean(f.Name)
		if f.Size < 0 {
			refuse(w, 400, "A file with less than nothing in it")
			return
		}
		in.Files[id] = f
		o.Files = append(o.Files, nearby.File{Name: f.Name, Size: f.Size})
		if len(in.Files) == 1 && strings.HasPrefix(f.Type, "text/plain") {
			o.Text = f.Preview
		}
	}
	slices.SortFunc(o.Files, func(a, b nearby.File) int { return strings.Compare(a.Name, b.Name) })
	if o.Text != "" {
		o.Files = nil
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	ses := &session{id: token(), ip: remote(r), used: time.Now().Add(4 * time.Minute), cancel: cancel}
	s.mu.Lock()
	old := s.session
	if old != nil && time.Since(old.used) < 2*time.Minute {
		s.mu.Unlock()
		refuse(w, 409, "Busy with another transfer")
		return
	}
	s.session = ses
	s.mu.Unlock()
	if old != nil {
		s.hooks.Done(old.id, errors.New("the sender went away"))
	}
	ok := s.hooks.Ask(ctx, ses.id, o)
	s.mu.Lock()
	if s.session != ses || ctx.Err() != nil {
		ok = false
	}
	if !ok || o.Text != "" {
		if s.session == ses {
			s.session = nil
		}
		s.mu.Unlock()
		if ok {
			s.hooks.Done(ses.id, nil)
			w.WriteHeader(204)
			return
		}
		refuse(w, 403, "Declined")
		return
	}
	ses.files, ses.tokens, ses.left, ses.used, ses.cancel = in.Files, map[string]string{}, map[string]bool{}, time.Now(), func() {}
	for id := range in.Files {
		ses.tokens[id], ses.left[id] = token(), true
	}
	s.mu.Unlock()
	reply(w, 200, map[string]any{"sessionId": ses.id, "files": ses.tokens})
}

// Stop ends what's being received.
func (s *Service) Stop(ticket string) {
	s.mu.Lock()
	ses := s.session
	s.mu.Unlock()
	if ses != nil && ses.id == ticket {
		s.end(ses, context.Canceled)
	}
}

func (s *Service) end(ses *session, err error) {
	s.mu.Lock()
	ours := s.session == ses
	if ours {
		s.session = nil
	}
	s.mu.Unlock()
	if ours {
		ses.cancel()
		s.hooks.Done(ses.id, err)
	}
}

func (s *Service) upload(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id := q.Get("fileId")
	s.mu.Lock()
	ses := s.session
	ok := ses != nil && ses.id == q.Get("sessionId") && ses.ip == remote(r) && ses.left[id] && subtle.ConstantTimeCompare([]byte(ses.tokens[id]), []byte(q.Get("token"))) == 1
	if ok {
		delete(ses.left, id) // each file once
		ses.used = time.Now().Add(24 * time.Hour)
	}
	s.mu.Unlock()
	if !ok {
		refuse(w, 403, "That file wasn't agreed")
		return
	}
	f := ses.files[id]
	err := s.hooks.Save(ses.id, f.Name, f.Size, io.LimitReader(r.Body, f.Size+1)) // not a byte more than was agreed
	s.mu.Lock()
	ses.used = time.Now()
	last := len(ses.left) == 0
	s.mu.Unlock()
	if err != nil {
		s.end(ses, err)
		refuse(w, 500, "Couldn't save it")
		return
	}
	if last {
		s.end(ses, nil)
	}
	w.WriteHeader(200)
}

// --------------------------------------------------------------------------------------------- sending

// client talks to one device, and checks that its certificate is the one it announced.
func client(p peer) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 8 * time.Second,
		DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(c tls.ConnectionState) error {
			if len(p.Fingerprint) == 64 && !strings.EqualFold(fingerprint(c.PeerCertificates[0].Raw), p.Fingerprint) {
				return errors.New("this isn't the device that was found: its certificate is different")
			}
			return nil
		}}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (p peer) url(call string) string {
	return p.Protocol + "://" + net.JoinHostPort(p.ip, strconv.Itoa(p.Port)) + "/api/localsend/v2/" + call
}

func post(ctx context.Context, c *http.Client, url string, v any) (*http.Response, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return c.Do(req)
}

func (s *Service) register(ctx context.Context, p peer) error {
	res, err := post(ctx, client(p), p.url("register"), s.info(false))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	var i info
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&i); err != nil || i.Fingerprint == "" {
		return errors.New("no LocalSend there")
	}
	if i.Fingerprint != s.finger {
		i.Port, i.Protocol = p.Port, p.Protocol
		s.met(i, p.ip)
	}
	return nil
}

// Send offers files (or a message) to a device, waits for its person to accept, and sends them.
func (s *Service) Send(ctx context.Context, id string, files []nearby.Out, text, pin string, progress func(sent int64)) error {
	s.mu.Lock()
	p, found := s.peers[strings.TrimPrefix(id, prefix)]
	s.mu.Unlock()
	if !found {
		return errors.New("that device has gone")
	}
	offer := map[string]file{}
	if text != "" {
		files = []nearby.Out{{Name: "message.txt", Size: int64(len(text)), Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }}}
	}
	for i, f := range files {
		k := strconv.Itoa(i)
		t, _, _ := strings.Cut(mime.TypeByExtension(path.Ext(f.Name)), ";")
		if t == "" {
			t = "application/octet-stream"
		}
		offer[k] = file{ID: k, Name: f.Name, Size: f.Size, Type: t}
	}
	if text != "" {
		offer["0"] = file{ID: "0", Name: "message.txt", Size: int64(len(text)), Type: "text/plain", Preview: text}
	}
	q := ""
	if pin != "" {
		q = "?pin=" + url.QueryEscape(pin)
	}
	c := client(p)
	res, err := post(ctx, c, p.url("prepare-upload")+q, map[string]any{"info": s.info(false), "files": offer})
	if err != nil {
		return err
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 200:
	case 204:
		return nil
	case 401:
		return nearby.ErrPIN
	case 403:
		return errors.New("it was declined")
	case 409:
		return errors.New("that device is busy with another transfer")
	case 429:
		return errors.New("too many tries: wait a few minutes")
	default:
		return fmt.Errorf("that device said %s", res.Status)
	}
	var ok struct {
		Session string            `json:"sessionId"`
		Files   map[string]string `json:"files"`
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&ok); err != nil {
		return err
	}
	var sent int64
	for i, f := range files {
		k := strconv.Itoa(i)
		tok, wanted := ok.Files[k]
		if !wanted {
			continue // the person left this one out
		}
		if err := sendOne(ctx, c, p, url.Values{"sessionId": {ok.Session}, "fileId": {k}, "token": {tok}}, f, func(n int64) { sent += n; progress(sent) }); err != nil {
			end, stop := context.WithTimeout(context.Background(), 3*time.Second)
			if res, e := post(end, c, p.url("cancel")+"?sessionId="+url.QueryEscape(ok.Session), nil); e == nil {
				res.Body.Close()
			}
			stop()
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return nil
}

func sendOne(ctx context.Context, c *http.Client, p peer, q url.Values, f nearby.Out, moved func(int64)) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	req, err := http.NewRequestWithContext(ctx, "POST", p.url("upload")+"?"+q.Encode(), &counter{in, moved})
	if err != nil {
		return err
	}
	req.ContentLength = f.Size
	if f.Size == 0 {
		req.Body = http.NoBody
	}
	res, err := c.Do(req)
	if err != nil {
		return err
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("that device said %s", res.Status)
	}
	return nil
}

type counter struct {
	io.Reader
	moved func(int64)
}

func (c *counter) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	if n > 0 {
		c.moved(int64(n))
	}
	return n, err
}
