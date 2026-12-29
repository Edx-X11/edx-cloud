// Package nearby is how EDX Drives on the same network find each other and send files and messages.
//
// Finding: each device says hello to a multicast group (239.255.42.99, UDP port 53427) with its name, its id and the
// port its drive is on. Devices that hear it knock on that port, so each learns of the other.
//
// Sending: over TLS 1.3 to the drive's own port, asking for the server name [ServerName]. Both sides show the
// certificate their device made for itself. A device's id is the SHA-256 of its public key, so an id can't be borrowed:
// a sender knows it has reached the device it chose, and a receiver can remember a device to trust.
//
//	POST /n/hello          my card, for yours
//	POST /n/offer          what I'd like to send; answered once the person decides, with a ticket
//	PUT  /n/file/{ticket}/{number}   one file
//	POST /n/stop/{ticket}  I've stopped
package nearby

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	// ServerName is what one drive asks another for, so that browsers are never asked for a certificate.
	ServerName = "nearby.edx-drive.internal"
	// Port is where a drive usually is.
	Port = 8443
	// Group is where devices say hello.
	Group = "239.255.42.99:53427"

	most = 100_000 // files in one go
)

// Card is how a device describes itself.
type Card struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	System string `json:"system"`
	Kind   string `json:"kind"` // computer or phone
	Port   int    `json:"port"`
}

// Device is one that was found.
type Device struct {
	Card
	IP   string    `json:"ip"`
	Seen time.Time `json:"seen"`
	Via  string    `json:"via,omitempty"` // another app's name, if that's how it was found
}

// File is one on offer.
type File struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// Offer is what another device would like to send here: files, or a message.
type Offer struct {
	From  Card   `json:"from"`
	Files []File `json:"files,omitempty"`
	Text  string `json:"text,omitempty"`
	PIN   string `json:"pin,omitempty"`
}

// Hooks are what the program around this package decides.
type Hooks struct {
	Card func() Card // the id is filled in here
	// PIN that senders have to give, or "".
	PIN func() string
	// On says whether receiving is switched on.
	On func() bool
	// Trusted says whether the person has chosen to always accept from a device.
	Trusted func(id string) bool
	// Ask decides about an offer, waiting for the person if need be. The context ends if the sender gives up.
	Ask func(ctx context.Context, ticket string, o Offer) bool
	// Save stores one accepted file. The name may have folders in it, always clean and relative.
	Save func(ticket, name string, size int64, body io.Reader) error
	// Done is told when everything in an offer has arrived, or it has failed.
	Done func(ticket string, err error)
}

// Service is this device on the network.
type Service struct {
	hooks Hooks
	cert  tls.Certificate
	id    string

	mu      sync.Mutex
	devices map[string]Device
	tickets map[string]*ticket
	asking  map[string]bool
	wrong   map[string]int
}

type ticket struct {
	from  string // id
	files []File
	state []byte // for each file: waiting, coming or here
	left  int
	used  time.Time
	stop  context.CancelFunc
	ctx   context.Context
}

const (
	waiting = iota
	coming
	arrived
)

// ID is the id of whoever holds a certificate.
func ID(c *x509.Certificate) string {
	h := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	return hex.EncodeToString(h[:])
}

// New makes the service. It only answers through [Service.Handler] until [Service.Run].
func New(cert tls.Certificate, h Hooks) (*Service, error) {
	x, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, err
	}
	return &Service{hooks: h, cert: cert, id: ID(x), devices: map[string]Device{}, tickets: map[string]*ticket{}, asking: map[string]bool{}, wrong: map[string]int{}}, nil
}

// TLS is how the drive's port answers other drives. It gives nil for everyone else.
func (s *Service) TLS(h *tls.ClientHelloInfo) (*tls.Config, error) {
	if h.ServerName != ServerName {
		return nil, nil
	}
	return &tls.Config{Certificates: []tls.Certificate{s.cert}, ClientAuth: tls.RequireAnyClientCert, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}, nil
}

func (s *Service) card() Card {
	c := s.hooks.Card()
	c.ID = s.id
	return c
}

// Here describes the device this runs on.
func Here(name string, port int) Card {
	c := Card{Name: name, Port: port, Kind: "computer",
		System: map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux", "freebsd": "FreeBSD", "android": "Android", "ios": "iOS"}[runtime.GOOS]}
	if m := os.Getenv("EDX_DRIVE_MOBILE"); m != "" {
		c.Kind, c.System = "phone", m
	}
	return c
}

// Tidy makes a card from outside safe to show.
func Tidy(c Card) Card {
	cut := func(s string, n int) string {
		s = strings.Map(func(r rune) rune {
			if r < 32 || r == 127 {
				return -1
			}
			return r
		}, strings.ToValidUTF8(s, ""))
		if r := []rune(s); len(r) > n {
			s = string(r[:n])
		}
		return s
	}
	c.Name, c.System = cut(c.Name, 60), cut(c.System, 40)
	if c.Name == "" {
		c.Name = "A device"
	}
	if c.Kind != "phone" {
		c.Kind = "computer"
	}
	if c.Port < 1 || c.Port > 65535 {
		c.Port = Port
	}
	return c
}

// ------------------------------------------------------------------------------------------- finding

type hello struct {
	EDX string `json:"edx"` // "hello" asks for an answer, "hi" is one
	Card
}

// Listen joins a group on every network.
func Listen(group string) []*net.UDPConn {
	to, _ := net.ResolveUDPAddr("udp4", group)
	var out []*net.UDPConn
	list, _ := net.Interfaces()
	for _, i := range list {
		if i.Flags&net.FlagUp != 0 && i.Flags&net.FlagMulticast != 0 {
			if c, err := net.ListenMulticastUDP("udp4", &i, to); err == nil {
				out = append(out, c)
			}
		}
	}
	if len(out) == 0 {
		if c, err := net.ListenMulticastUDP("udp4", nil, to); err == nil {
			out = append(out, c)
		}
	}
	return out
}

// Run finds and is found until the context ends.
func (s *Service) Run(ctx context.Context) error {
	conns := Listen(Group)
	if len(conns) == 0 {
		return errors.New("the network can't be listened to")
	}
	for _, c := range conns {
		go s.hear(ctx, c)
	}
	defer func() {
		for _, c := range conns {
			c.Close()
		}
	}()
	for i := 0; ; i++ {
		s.Announce()
		wait := 30 * time.Second
		if i < 2 {
			wait = time.Duration(i+1) * 700 * time.Millisecond
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
	}
}

// Announce says hello on every network.
func (s *Service) Announce() { s.shout("hello") }

func (s *Service) shout(what string) {
	if !s.hooks.On() {
		return
	}
	b, _ := json.Marshal(hello{what, s.card()})
	Shout(Group, b)
}

// Shout sends one packet to a group on every network.
func Shout(group string, b []byte) {
	to, _ := net.ResolveUDPAddr("udp4", group)
	for _, a := range Addresses() {
		// sending from an address sends on its network
		if c, err := net.DialUDP("udp4", &net.UDPAddr{IP: a.AsSlice()}, to); err == nil {
			c.Write(b)
			c.Close()
		}
	}
}

func (s *Service) hear(ctx context.Context, c *net.UDPConn) {
	b := make([]byte, 4096)
	for ctx.Err() == nil {
		n, from, err := c.ReadFromUDP(b)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		var h hello
		if json.Unmarshal(b[:n], &h) != nil || h.EDX != "hello" && h.EDX != "hi" || len(h.ID) != 64 || h.ID == s.id {
			continue
		}
		d := s.met(h.Card, from.IP.String())
		if h.EDX == "hello" && s.hooks.On() {
			go func() {
				c, stop := context.WithTimeout(ctx, 4*time.Second)
				defer stop()
				if s.knock(c, d) != nil {
					s.shout("hi") // a firewall may stop the knock and let this through
				}
			}()
		}
	}
}

func (s *Service) met(c Card, ip string) Device {
	d := Device{Card: Tidy(c), IP: ip, Seen: time.Now()}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, known := s.devices[c.ID]; known || len(s.devices) < 500 {
		s.devices[c.ID] = d
	}
	return d
}

// Devices lists those heard from in the last few minutes.
func (s *Service) Devices() []Device {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []Device{}
	for k, d := range s.devices {
		if time.Since(d.Seen) > 3*time.Minute {
			delete(s.devices, k)
			continue
		}
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b Device) int {
		return strings.Compare(strings.ToLower(a.Name)+a.ID, strings.ToLower(b.Name)+b.ID)
	})
	return out
}

// Device finds one by its id.
func (s *Service) Device(id string) (Device, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.devices[id]
	return d, ok
}

// Scan knocks on every address of the local networks, for networks that don't pass hellos on.
func (s *Service) Scan(ctx context.Context) {
	var wg sync.WaitGroup
	slots := make(chan struct{}, 64)
	for _, a := range Addresses() {
		if !a.IsPrivate() {
			continue
		}
		b := a.As4()
		for i := 1; i < 255; i++ {
			b[3] = byte(i)
			ip := netip.AddrFrom4(b)
			if ip == a {
				continue
			}
			wg.Add(1)
			slots <- struct{}{}
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				c, stop := context.WithTimeout(ctx, 900*time.Millisecond)
				defer stop()
				s.Knock(c, ip.String(), Port)
			}()
		}
	}
	wg.Wait()
}

// Knock asks one address whether a drive is there.
func (s *Service) Knock(ctx context.Context, ip string, port int) error {
	return s.knock(ctx, Device{Card: Card{Port: port}, IP: ip})
}

func (s *Service) knock(ctx context.Context, d Device) error {
	var c Card
	id, err := s.call(ctx, d, "hello", s.card(), &c)
	if err != nil {
		return err
	}
	if id != s.id {
		c.ID, c.Port = id, d.Port // what the certificate says, whatever the card does
		s.met(c, d.IP)
	}
	return nil
}

// ------------------------------------------------------------------------------------------- receiving

func reply(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, why string) {
	reply(w, code, map[string]string{"error": why})
}

func token() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var carrier = netip.MustParsePrefix("100.64.0.0/10") // also what Tailscale hands out

// Local says whether an address is on a network this device is on.
func Local(ip netip.Addr) bool {
	ip = ip.Unmap()
	if ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() || carrier.Contains(ip) {
		return true
	}
	// some networks, such as universities', give out public addresses: being on the same one counts
	l, _ := net.InterfaceAddrs()
	return slices.ContainsFunc(l, func(a net.Addr) bool {
		p, err := netip.ParsePrefix(a.String())
		return err == nil && p.Bits() >= 16 && p.Contains(ip)
	})
}

// Handler answers other drives under /n/. Strangers from the internet get nothing, even when the drive's port is open to it.
func (s *Service) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /n/hello", s.greet)
	m.HandleFunc("POST /n/offer", s.offered)
	m.HandleFunc("PUT /n/file/{ticket}/{n}", s.receive)
	m.HandleFunc("POST /n/stop/{ticket}", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		t := s.tickets[r.PathValue("ticket")]
		ok := t != nil && t.from == who(r)
		s.mu.Unlock()
		if ok {
			s.end(r.PathValue("ticket"), errors.New("the sender stopped"))
		}
		reply(w, 200, true)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.TLS.ServerName != ServerName || len(r.TLS.PeerCertificates) == 0 {
			http.NotFound(w, r)
			return
		}
		ip, err := netip.ParseAddrPort(r.RemoteAddr)
		if (err != nil || !Local(ip.Addr())) && !s.hooks.Trusted(who(r)) {
			http.NotFound(w, r)
			return
		}
		if !s.hooks.On() {
			refuse(w, 403, "receiving is switched off there")
			return
		}
		m.ServeHTTP(w, r)
	})
}

// who is the device at the other end, by the key it has proved it holds.
func who(r *http.Request) string { return ID(r.TLS.PeerCertificates[0]) }

func remote(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	return h
}

func (s *Service) greet(w http.ResponseWriter, r *http.Request) {
	var c Card
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<14)).Decode(&c); err != nil {
		refuse(w, 400, "that isn't a card")
		return
	}
	if c.ID = who(r); c.ID != s.id {
		s.met(c, remote(r))
	}
	reply(w, 200, s.card())
}

func (s *Service) offered(w http.ResponseWriter, r *http.Request) {
	var o Offer
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<20)).Decode(&o); err != nil {
		refuse(w, 400, "that isn't an offer")
		return
	}
	id, ip := who(r), remote(r)
	o.From = Tidy(o.From)
	o.From.ID = id
	if pin := s.hooks.PIN(); pin != "" && !s.hooks.Trusted(id) {
		s.mu.Lock()
		tries := s.wrong[ip]
		s.mu.Unlock()
		if tries >= 5 {
			refuse(w, 429, "too many wrong PINs: wait ten minutes")
			return
		}
		if subtle.ConstantTimeCompare([]byte(o.PIN), []byte(pin)) != 1 {
			if o.PIN != "" {
				s.mu.Lock()
				if s.wrong[ip]++; s.wrong[ip] == 1 {
					time.AfterFunc(10*time.Minute, func() { s.mu.Lock(); delete(s.wrong, ip); s.mu.Unlock() })
				}
				s.mu.Unlock()
			}
			refuse(w, 401, "that device wants a PIN")
			return
		}
	}
	o.PIN = ""
	if len(o.Text) > 100_000 || len(o.Files) > most || (len(o.Files) == 0) == (o.Text == "") {
		refuse(w, 400, "offer some files, or a message")
		return
	}
	for i := range o.Files {
		o.Files[i].Name = Clean(o.Files[i].Name)
		if o.Files[i].Size < 0 {
			refuse(w, 400, "a file can't have less than nothing in it")
			return
		}
	}
	name := token()
	s.mu.Lock()
	for k, t := range s.tickets { // offers whose sender vanished
		if time.Since(t.used) > 5*time.Minute && !slices.Contains(t.state, coming) {
			delete(s.tickets, k)
			go s.hooks.Done(k, errors.New("the sender went away"))
		}
	}
	busy := s.asking[id] || len(s.asking) >= 5 || len(s.tickets) >= 20 // nobody gets to bury the person in questions
	if !busy {
		s.asking[id] = true
	}
	s.mu.Unlock()
	if busy {
		refuse(w, 409, "that device is busy: try again in a moment")
		return
	}
	ok := s.hooks.Ask(r.Context(), name, o)
	s.mu.Lock()
	delete(s.asking, id)
	if ok && r.Context().Err() == nil && o.Text == "" {
		ctx, stop := context.WithCancel(context.Background())
		s.tickets[name] = &ticket{from: id, files: o.Files, state: make([]byte, len(o.Files)), left: len(o.Files), used: time.Now(), stop: stop, ctx: ctx}
	}
	s.mu.Unlock()
	switch {
	case !ok:
		refuse(w, 403, "it was declined")
	case r.Context().Err() != nil:
		s.hooks.Done(name, errors.New("the sender stopped"))
	case o.Text != "":
		s.hooks.Done(name, nil)
		reply(w, 200, map[string]string{})
	default:
		reply(w, 200, map[string]string{"ticket": name})
	}
}

// Stop ends something being received.
func (s *Service) Stop(ticket string) { s.end(ticket, context.Canceled) }

func (s *Service) end(name string, err error) {
	s.mu.Lock()
	t := s.tickets[name]
	delete(s.tickets, name)
	s.mu.Unlock()
	if t != nil {
		t.stop()
		s.hooks.Done(name, err)
	}
}

type stopping struct {
	ctx context.Context
	io.Reader
}

func (s stopping) Read(b []byte) (int, error) {
	if s.ctx.Err() != nil {
		return 0, s.ctx.Err()
	}
	return s.Reader.Read(b)
}

func (s *Service) receive(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("ticket")
	n, err := strconv.Atoi(r.PathValue("n"))
	s.mu.Lock()
	t := s.tickets[name]
	ok := err == nil && t != nil && t.from == who(r) && n >= 0 && n < len(t.files)
	had, busy := ok && t.state[n] == arrived, ok && t.state[n] == coming
	if ok && !had && !busy {
		t.state[n] = coming
	}
	s.mu.Unlock()
	if !ok {
		refuse(w, 403, "that file wasn't agreed, or it's over")
		return
	}
	if busy { // a broken connection that hasn't been noticed yet
		refuse(w, 503, "still busy with the last try")
		return
	}
	if had { // the sender missed the answer and is asking again
		reply(w, 200, true)
		return
	}
	defer func() {
		s.mu.Lock()
		if t.state[n] == coming { // to be sent again
			t.state[n] = waiting
		}
		t.used = time.Now()
		s.mu.Unlock()
	}()
	f := t.files[n]
	if r.ContentLength != f.Size {
		err = errors.New("that isn't the size that was agreed")
	} else {
		err = s.hooks.Save(name, f.Name, f.Size, stopping{t.ctx, io.LimitReader(r.Body, f.Size)})
	}
	s.mu.Lock()
	if err == nil {
		t.state[n] = arrived
		t.left--
	}
	last := t.left == 0
	s.mu.Unlock()
	if err != nil {
		refuse(w, 500, err.Error())
		return
	}
	if last {
		s.end(name, nil)
	}
	reply(w, 200, true)
}

// --------------------------------------------------------------------------------------------- sending

// client talks to one device, and only if its certificate has the id that was found.
func (s *Service) client(d Device) *http.Client {
	return &http.Client{Transport: &http.Transport{Proxy: nil, TLSHandshakeTimeout: 8 * time.Second, IdleConnTimeout: 20 * time.Second, MaxIdleConnsPerHost: 1,
		DialContext: (&net.Dialer{Timeout: 5 * time.Second}).DialContext,
		TLSClientConfig: &tls.Config{ServerName: ServerName, InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{s.cert},
			VerifyConnection: func(c tls.ConnectionState) error {
				if d.ID != "" && ID(c.PeerCertificates[0]) != d.ID {
					return errors.New("this isn't the device that was found: its key is different")
				}
				return nil
			}}}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func (d Device) url(call string) string {
	return "https://" + net.JoinHostPort(d.IP, strconv.Itoa(d.Port)) + "/n/" + call
}

// ErrPIN means the other device wants a PIN, or a different one.
var ErrPIN = errors.New("that device wants a PIN")

// said is a refusal, in the other device's words.
type said string

func (s said) Error() string { return string(s) }

func (s *Service) call(ctx context.Context, d Device, what string, q, out any) (id string, err error) {
	c := s.client(d)
	defer c.CloseIdleConnections()
	b, err := json.Marshal(q)
	if err != nil {
		return "", err
	}
	return do(ctx, c, "POST", d.url(what), bytes.NewReader(b), int64(len(b)), out)
}

func do(ctx context.Context, c *http.Client, method, url string, body io.Reader, size int64, out any) (string, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, body)
	if err != nil {
		return "", err
	}
	req.ContentLength = size
	if size == 0 {
		req.Body = http.NoBody
	}
	res, err := c.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode == 401 {
		return "", ErrPIN
	}
	if res.StatusCode != 200 {
		var e struct{ Error string }
		if json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&e) != nil || e.Error == "" {
			return "", errors.New("there's no EDX Drive there")
		}
		if res.StatusCode == 503 {
			return "", errors.New(e.Error) // worth another try
		}
		return "", said(e.Error)
	}
	return ID(res.TLS.PeerCertificates[0]), json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(out)
}

// Out is a file to send.
type Out struct {
	Name string
	Size int64
	Open func() (io.ReadCloser, error)
}

// Send offers files (or a message) to a device, waits for its person to accept, and sends them. A file that breaks off
// is tried again. Progress is told as bytes go out.
func (s *Service) Send(ctx context.Context, d Device, files []Out, text, pin string, progress func(sent int64)) error {
	o := Offer{From: s.card(), Text: text, PIN: pin}
	for _, f := range files {
		o.Files = append(o.Files, File{f.Name, f.Size})
	}
	var ok struct{ Ticket string }
	if _, err := s.call(ctx, d, "offer", o, &ok); err != nil || text != "" {
		return err
	}
	c := s.client(d)
	defer c.CloseIdleConnections()
	var sent int64
	for i, f := range files {
		var err error
		for try := range 4 {
			var part int64
			if err = s.file(ctx, c, d.url("file/"+ok.Ticket+"/"+strconv.Itoa(i)), f, func(n int64) { part += n; progress(sent + part) }); err == nil {
				break
			}
			var no said
			if ctx.Err() != nil || errors.As(err, &no) {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(time.Duration(1<<try) * time.Second):
			}
		}
		if err != nil {
			end, stop := context.WithTimeout(context.Background(), 3*time.Second)
			s.call(end, d, "stop/"+ok.Ticket, true, new(bool)) // so it doesn't wait for the rest
			stop()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		sent += f.Size
	}
	return nil
}

func (s *Service) file(ctx context.Context, c *http.Client, url string, f Out, moved func(int64)) error {
	in, err := f.Open()
	if err != nil {
		return said(err.Error())
	}
	defer in.Close()
	_, err = do(ctx, c, "PUT", url, &counter{in, moved}, f.Size, new(bool))
	return err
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
