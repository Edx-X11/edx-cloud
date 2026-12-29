package drive

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
	"github.com/Edx-X11/edx-cloud/internal/pake"
)

// Sending with a code: one device shows "42-amber-otter", the other types it in. The number finds the sender on the
// network; the words, which are never sent, prove each to the other (see the pake package).

const (
	codeLife  = 30 * time.Minute
	codeTries = 5
)

// Offered is a file on offer.
type Offered struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	open func(ctx context.Context) (io.ReadCloser, error)
}

type offer struct {
	code  string
	files []Offered
	tries int
	made  time.Time
	keys  map[string][]byte
	moved func(n int64)
	done  func(ok bool)
	out   int64
}

// Codes holds what's on offer, and answers devices that come for it.
type Codes struct {
	mu     sync.Mutex
	offers map[int]*offer
	cert   func() []byte
}

func newCodes(cert func() []byte) *Codes {
	return &Codes{offers: map[int]*offer{}, cert: cert}
}

// Offer puts files up under a new code.
func (c *Codes) Offer(files []Offered, moved func(int64), done func(bool)) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i := 0; i < 50; i++ {
		code, n, err := pake.NewCode()
		if err != nil {
			return "", err
		}
		if o := c.offers[n]; o != nil && time.Since(o.made) < codeLife {
			continue
		}
		c.offers[n] = &offer{code: code, files: files, made: time.Now(), keys: map[string][]byte{}, moved: moved, done: done}
		return code, nil
	}
	return "", errors.New("too many codes at once")
}

// Withdraw takes an offer back.
func (c *Codes) Withdraw(code string) {
	_, n, err := pake.Tidy(code)
	if err != nil {
		return
	}
	c.mu.Lock()
	o := c.offers[n]
	if o != nil && o.code == code {
		delete(c.offers, n)
	} else {
		o = nil
	}
	c.mu.Unlock()
	if o != nil && o.done != nil {
		o.done(false)
	}
}

func (c *Codes) find(n int) *offer {
	o := c.offers[n]
	if o == nil || time.Since(o.made) > codeLife {
		return nil
	}
	return o
}

type codeCall struct {
	N     int    `json:"n"`
	ID    string `json:"id"`
	Msg   []byte `json:"msg"`
	Proof []byte `json:"proof"`
}

// Handler answers under /x/.
func (c *Codes) Handler() http.Handler {
	m := http.NewServeMux()
	read := func(w http.ResponseWriter, r *http.Request) (codeCall, bool) {
		var in codeCall
		err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in)
		if err != nil {
			fail(w, 400, "that isn't a request")
		}
		return in, err == nil
	}
	m.HandleFunc("POST /x/meet", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read(w, r)
		if !ok {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		o := c.find(in.N)
		if o == nil {
			fail(w, 404, errNoSuch.Error())
			return
		}
		// each meeting is one guess for whoever is asking: count it now, and forgive it once they've proved themselves
		if o.tries++; o.tries > codeTries {
			fail(w, 403, "too many wrong tries: ask for a new code")
			return
		}
		side, mine, err := pake.Start(o.code, false)
		if err == nil {
			var key []byte
			if key, err = side.Finish(in.Msg, c.cert()); err == nil {
				id := token(16)
				o.keys[id] = key
				answer(w, codeCall{ID: id, Msg: mine, Proof: pake.Proof(key, "sender")})
				return
			}
		}
		fail(w, 400, err.Error())
	})
	check := func(n int, id, label string, proof []byte) *offer {
		o := c.find(n)
		if o == nil || o.keys[id] == nil || !pake.Check(o.keys[id], label, proof) {
			return nil
		}
		return o
	}
	m.HandleFunc("POST /x/list", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read(w, r)
		if !ok {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		o := check(in.N, in.ID, "receiver", in.Proof)
		if o == nil {
			fail(w, 403, "wrong code")
			return
		}
		o.tries = 0
		answer(w, o.files)
	})
	m.HandleFunc("GET /x/file", func(w http.ResponseWriter, r *http.Request) {
		n, _ := strconv.Atoi(r.FormValue("n"))
		i, _ := strconv.Atoi(r.FormValue("i"))
		proof, _ := hex.DecodeString(r.Header.Get("X-Proof"))
		c.mu.Lock()
		o := check(n, r.FormValue("id"), "file "+strconv.Itoa(i), proof)
		c.mu.Unlock()
		if o == nil || i < 0 || i >= len(o.files) {
			fail(w, 403, "wrong code")
			return
		}
		f, err := o.files[i].open(r.Context())
		if err != nil {
			fail(w, 404, "that file has gone")
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Content-Length", strconv.FormatInt(o.files[i].Size, 10))
		io.Copy(w, &meter{f, func(k int64) {
			c.mu.Lock()
			o.out += k
			sent := o.out
			c.mu.Unlock()
			if o.moved != nil {
				o.moved(sent)
			}
		}})
	})
	m.HandleFunc("POST /x/done", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read(w, r)
		if !ok {
			return
		}
		c.mu.Lock()
		o := check(in.N, in.ID, "done", in.Proof)
		if o != nil {
			delete(c.offers, in.N) // a code works once
		}
		c.mu.Unlock()
		if o == nil {
			fail(w, 403, "wrong code")
			return
		}
		if o.done != nil {
			o.done(true)
		}
		answer(w, true)
	})
	return m
}

type meter struct {
	io.Reader
	moved func(int64)
}

func (m *meter) Read(b []byte) (int, error) {
	n, err := m.Reader.Read(b)
	if n > 0 && m.moved != nil {
		m.moved(int64(n))
	}
	return n, err
}

type whisper struct {
	EDX  string `json:"edx"`
	N    int    `json:"n"`
	Port int    `json:"port,omitempty"`
}

// Answer listens on the network for devices looking for one of the numbers on offer.
func (c *Codes) Answer(ctx context.Context, port func() int) {
	hear := func(l *net.UDPConn) {
		go func() { <-ctx.Done(); l.Close() }()
		b := make([]byte, 512)
		for {
			n, from, err := l.ReadFromUDP(b)
			if err != nil {
				if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(200 * time.Millisecond)
				continue
			}
			var q whisper
			if json.Unmarshal(b[:n], &q) != nil || q.EDX != "find" {
				continue
			}
			c.mu.Lock()
			have := c.find(q.N) != nil
			c.mu.Unlock()
			if have {
				a, _ := json.Marshal(whisper{"here", q.N, port()})
				l.WriteToUDP(a, from)
			}
		}
	}
	for _, l := range nearby.Listen(nearby.Group) {
		go hear(l)
	}
}

// lookFor asks the local network who has a number, and tells of each answer.
func lookFor(ctx context.Context, n int) <-chan string {
	out := make(chan string, 16)
	to, _ := net.ResolveUDPAddr("udp4", nearby.Group)
	q, _ := json.Marshal(whisper{EDX: "find", N: n})
	var wg sync.WaitGroup
	for _, a := range nearby.Addresses() {
		l, err := net.ListenUDP("udp4", &net.UDPAddr{IP: a.AsSlice()})
		if err != nil {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer l.Close()
			b := make([]byte, 512)
			for i := 0; i < 8 && ctx.Err() == nil; i++ {
				l.WriteToUDP(q, to)
				l.SetReadDeadline(time.Now().Add(600 * time.Millisecond))
				for {
					k, from, err := l.ReadFromUDP(b)
					if err != nil {
						break
					}
					var h whisper
					if json.Unmarshal(b[:k], &h) == nil && h.EDX == "here" && h.N == n && h.Port > 0 {
						select {
						case out <- net.JoinHostPort(from.IP.String(), strconv.Itoa(h.Port)):
						default:
						}
					}
				}
			}
		}()
	}
	go func() { wg.Wait(); close(out) }()
	return out
}

// Incoming is a transfer by code that has been agreed: what's coming, and how to fetch it.
type Incoming struct {
	Files []Offered
	host  string
	n     int
	id    string
	key   []byte
	web   *http.Client
}

// Meet finds the sender of a code on the local network, or at a given address ("drive.example.com:8443"), and proves
// both sides know it. Others are devices already known about, to ask as well.
func Meet(ctx context.Context, code, host string, others ...string) (*Incoming, error) {
	code, n, err := pake.Tidy(code)
	if err != nil {
		return nil, err
	}
	if host != "" {
		host = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(host), "https://"), "/")
		if _, _, err := net.SplitHostPort(host); err != nil {
			host = net.JoinHostPort(strings.Trim(host, "[]"), "443")
		}
		return meet(ctx, code, n, host)
	}
	last := errors.New("no device on this network is sending with that code")
	tried := map[string]bool{}
	hosts := make(chan string)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		defer close(hosts)
		found := lookFor(ctx, n)
		give := func(h string) bool {
			select {
			case hosts <- h:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for _, h := range others {
			if !give(h) {
				return
			}
		}
		for h := range found {
			if !give(h) {
				return
			}
		}
	}()
	for h := range hosts {
		if tried[h] {
			continue
		}
		tried[h] = true
		// two devices may have the same number at once: only one has the same words
		in, err := meet(ctx, code, n, h)
		if err == nil {
			return in, nil
		}
		if !errors.Is(err, errNoSuch) && !slices.Contains(others, h) {
			last = err
		}
	}
	return nil, last
}

var errNoSuch = errors.New("nothing is being sent with that code")

var errWrongCode = errors.New("the code is wrong, or another device got in between")

// proxyFor leaves a proxy out of it for addresses on the local network, which it couldn't reach.
func proxyFor(r *http.Request) (*url.URL, error) {
	if ip, err := netip.ParseAddr(r.URL.Hostname()); err == nil && nearby.Local(ip) {
		return nil, nil
	}
	return http.ProxyFromEnvironment(r)
}

func meet(ctx context.Context, code string, n int, host string) (*Incoming, error) {
	side, mine, err := pake.Start(code, true)
	if err != nil {
		return nil, err
	}
	// any certificate will do to begin with: the exchange proves it's the sender's, and from then on it must stay the same
	var mu sync.Mutex
	var pinned []byte
	in := &Incoming{host: host, n: n, web: &http.Client{Transport: &http.Transport{Proxy: proxyFor, TLSHandshakeTimeout: 10 * time.Second,
		DialContext: (&net.Dialer{Timeout: 6 * time.Second}).DialContext, ResponseHeaderTimeout: 30 * time.Second,
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true, VerifyConnection: func(s tls.ConnectionState) error {
			h := sha256.Sum256(s.PeerCertificates[0].Raw)
			mu.Lock()
			defer mu.Unlock()
			if pinned == nil {
				pinned = h[:]
			}
			if !bytes.Equal(pinned, h[:]) {
				return errWrongCode
			}
			return nil
		}}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	var a codeCall
	if err := in.call(ctx, "meet", codeCall{N: n, Msg: mine}, &a); err != nil {
		return nil, err
	}
	key, err := side.Finish(a.Msg, pinned)
	if err != nil {
		return nil, err
	}
	if !pake.Check(key, "sender", a.Proof) {
		return nil, errWrongCode
	}
	in.id, in.key = a.ID, key
	if err := in.call(ctx, "list", codeCall{N: n, ID: a.ID, Proof: pake.Proof(key, "receiver")}, &in.Files); err != nil {
		return nil, err
	}
	for i := range in.Files {
		in.Files[i].Name = nearby.Clean(in.Files[i].Name)
		if in.Files[i].Size < 0 {
			return nil, errors.New("the sender's list makes no sense")
		}
	}
	return in, nil
}

func (in *Incoming) call(ctx context.Context, what string, q, out any) error {
	b, _ := json.Marshal(q)
	req, err := http.NewRequestWithContext(ctx, "POST", "https://"+in.host+"/x/"+what, bytes.NewReader(b))
	if err != nil {
		return err
	}
	res, err := in.web.Do(req)
	if err != nil {
		return fmt.Errorf("couldn't reach the sender: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		var e struct{ Error string }
		json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e)
		if e.Error == "" {
			e.Error = "the sender said " + res.Status
		}
		if res.StatusCode == 404 {
			return errNoSuch
		}
		return errors.New(e.Error)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(out)
}

// Fetch brings every file, handing each to save.
func (in *Incoming) Fetch(ctx context.Context, save func(name string, size int64, r io.Reader) error, moved func(int64)) error {
	var total int64
	for i, f := range in.Files {
		req, err := http.NewRequestWithContext(ctx, "GET", fmt.Sprintf("https://%s/x/file?n=%d&i=%d&id=%s", in.host, in.n, i, in.id), nil)
		if err != nil {
			return err
		}
		req.Header.Set("X-Proof", hex.EncodeToString(pake.Proof(in.key, "file "+strconv.Itoa(i))))
		res, err := in.web.Do(req)
		if err != nil {
			return err
		}
		if res.StatusCode != 200 {
			res.Body.Close()
			return fmt.Errorf("%s: the sender said %s", f.Name, res.Status)
		}
		err = save(f.Name, f.Size, &meter{io.LimitReader(res.Body, f.Size), func(n int64) {
			total += n
			if moved != nil {
				moved(total)
			}
		}})
		res.Body.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
	}
	return in.call(ctx, "done", codeCall{N: in.n, ID: in.id, Proof: pake.Proof(in.key, "done")}, nil)
}

// CodeServer offers files by code without the rest of EDX Drive running, for "edx-drive send".
func CodeServer(ctx context.Context, cert tls.Certificate, port int) (*Codes, int, error) {
	l, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		return nil, 0, err
	}
	h := hashBytes(cert.Certificate[0])
	c := newCodes(func() []byte { return h })
	srv := &http.Server{Handler: c.Handler(), ReadHeaderTimeout: 10 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}, ErrorLog: quiet}
	go srv.ServeTLS(l, "", "")
	context.AfterFunc(ctx, func() { srv.Close() })
	at := l.Addr().(*net.TCPAddr).Port
	c.Answer(ctx, func() int { return at })
	return c, at, nil
}

func hashBytes(b []byte) []byte { h := sha256.Sum256(b); return h[:] }
