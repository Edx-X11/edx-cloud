package nearby

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type drive struct {
	*Service
	Device
	mu      sync.Mutex
	files   map[string]string
	texts   []string
	ended   []error
	pin     string
	no, off bool
	trusted map[string]bool
	failing int
	asked   int
}

func (d *drive) sees(o *drive) { d.met(o.Card, o.IP) }

func newDrive(t *testing.T, name string) *drive {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, x, x, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	d := &drive{files: map[string]string{}, trusted: map[string]bool{}}
	d.Service, err = New(tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}, Hooks{
		Card: func() Card { return Here(name, d.Port) }, PIN: func() string { return d.pin }, On: func() bool { return !d.off },
		Trusted: func(id string) bool { return d.trusted[id] },
		Ask: func(_ context.Context, _ string, o Offer) bool {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.asked++
			if o.Text != "" {
				d.texts = append(d.texts, o.From.Name+": "+o.Text)
			}
			return !d.no
		},
		Save: func(_, name string, size int64, r io.Reader) error {
			b, err := io.ReadAll(r)
			d.mu.Lock()
			defer d.mu.Unlock()
			if d.failing > 0 {
				d.failing--
				panic(http.ErrAbortHandler) // the connection breaks
			}
			if err == nil && int64(len(b)) != size {
				err = io.ErrUnexpectedEOF
			}
			d.files[name] = string(b)
			return err
		},
		Done: func(_ string, err error) { d.mu.Lock(); d.ended = append(d.ended, err); d.mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	s := httptest.NewUnstartedServer(d.Handler())
	s.Config.ErrorLog = log.New(io.Discard, "", 0)
	s.TLS = &tls.Config{GetConfigForClient: d.TLS}
	s.StartTLS()
	t.Cleanup(s.Close)
	d.Device = Device{Card: Card{ID: d.id, Name: name, Port: s.Listener.Addr().(*net.TCPAddr).Port}, IP: "127.0.0.1"}
	return d
}

func out(name, text string) Out {
	return Out{name, int64(len(text)), func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(text)), nil }}
}

func TestSending(t *testing.T) {
	a, b := newDrive(t, "Alba"), newDrive(t, "Brae")
	ctx := t.Context()
	if err := a.Knock(ctx, b.IP, b.Port); err != nil {
		t.Fatal(err)
	}
	if d, ok := a.Service.Device(b.id); !ok || d.Name != "Brae" {
		t.Error("Alba doesn't know Brae")
	}
	if d, ok := b.Service.Device(a.id); !ok || d.Name != "Alba" || d.Port != a.Port {
		t.Error("Brae doesn't know Alba", d)
	}
	big := string(bytes.Repeat([]byte("loch "), 400_000))
	var told int64
	if err := a.Send(ctx, b.Device, []Out{out("../../up.txt", "hi"), out("trip/big.bin", big), out("empty", "")}, "", "", func(n int64) { told = n }); err != nil {
		t.Fatal(err)
	}
	if b.files["up.txt"] != "hi" || b.files["trip/big.bin"] != big || len(b.files) != 3 || told != int64(len(big))+2 || len(b.ended) != 1 || b.ended[0] != nil {
		t.Error("not all of it arrived", len(b.files), told, b.ended)
	}
	if err := a.Send(ctx, b.Device, nil, "a message", "", nil); err != nil || len(b.texts) != 1 || b.texts[0] != "Alba: a message" {
		t.Error(err, b.texts)
	}
	b.no = true
	if err := a.Send(ctx, b.Device, []Out{out("x", "x")}, "", "", nil); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Error(err)
	}
	b.off = true
	if err := a.Knock(ctx, b.IP, b.Port); err == nil {
		t.Error("answers while switched off")
	}
}

func TestBrokenConnection(t *testing.T) {
	a, b := newDrive(t, "Alba"), newDrive(t, "Brae")
	b.failing = 1
	if err := a.Send(t.Context(), b.Device, []Out{out("x", "contents")}, "", "", func(int64) {}); err != nil || b.files["x"] != "contents" {
		t.Error("wasn't tried again:", err)
	}
}

func TestPIN(t *testing.T) {
	a, b := newDrive(t, "Alba"), newDrive(t, "Brae")
	b.pin = "2468"
	send := func(pin string) error {
		return a.Send(t.Context(), b.Device, []Out{out("x", "x")}, "", pin, func(int64) {})
	}
	if !errors.Is(send(""), ErrPIN) || !errors.Is(send("1"), ErrPIN) || send("2468") != nil {
		t.Error("the PIN isn't minded")
	}
	b.trusted[a.id] = true
	if send("") != nil {
		t.Error("a trusted device needs no PIN")
	}
	b.trusted[a.id] = false
	for range 5 {
		send("0")
	}
	if err := send("2468"); err == nil || errors.Is(err, ErrPIN) {
		t.Error("guessing isn't stopped:", err)
	}
}

func TestImpostors(t *testing.T) {
	a, b, c := newDrive(t, "Alba"), newDrive(t, "Brae"), newDrive(t, "Crag")
	// Crag at Brae's address
	fake := b.Device
	fake.Port = c.Port
	if err := a.Send(t.Context(), fake, []Out{out("x", "secret")}, "", "", nil); err == nil || c.asked > 0 {
		t.Error("sent to the wrong device")
	}
	// Crag says it's Alba: the certificate says otherwise
	lie := c.card()
	lie.ID = a.id
	var got Card
	if _, err := c.call(t.Context(), b.Device, "hello", lie, &got); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Service.Device(a.id); ok {
		t.Error("believed a borrowed id")
	}
	// a ticket is only good for the device it was given to
	b.tickets["t"] = &ticket{from: a.id, files: []File{{"x", 1}}, state: make([]byte, 1), left: 1, used: time.Now(), stop: func() {}, ctx: context.Background()}
	if _, err := do(t.Context(), c.client(b.Device), "PUT", b.url("file/t/0"), strings.NewReader("x"), 1, new(bool)); err == nil {
		t.Error("used another device's ticket")
	}
	if _, err := do(t.Context(), a.client(b.Device), "PUT", b.url("file/t/0"), strings.NewReader("xx"), 2, new(bool)); err == nil {
		t.Error("sent more than was agreed")
	}
	// a browser, with no certificate and another name
	web := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	if res, err := web.Post(b.url("hello"), "application/json", strings.NewReader("{}")); err == nil && res.StatusCode != 404 {
		t.Error(res.Status)
	}
	// the internet
	r := httptest.NewRequest("POST", "/n/hello", strings.NewReader("{}"))
	r.RemoteAddr = "203.0.113.9:5000"
	x, _ := x509.ParseCertificate(a.cert.Certificate[0])
	r.TLS = &tls.ConnectionState{ServerName: ServerName, PeerCertificates: []*x509.Certificate{x}}
	w := httptest.NewRecorder()
	b.Handler().ServeHTTP(w, r)
	if w.Code != 404 {
		t.Error("answers a stranger from the internet:", w.Code)
	}
}

func TestStopping(t *testing.T) {
	a, b := newDrive(t, "Alba"), newDrive(t, "Brae")
	ctx, stop := context.WithCancel(t.Context())
	err := a.Send(ctx, b.Device, []Out{{"x", 10, func() (io.ReadCloser, error) { stop(); return io.NopCloser(strings.NewReader("1234567890")), nil }}}, "", "", func(int64) {})
	if !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.ended) != 1 || b.ended[0] == nil {
		t.Error("Brae wasn't told:", b.ended)
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{"../../etc/passwd": "etc/passwd", `C:\Users\x.txt`: "C_/Users/x.txt", "a/./b/../c": "a/b/c", "": "file", "...": "file", "con.txt": "_con.txt", "a\x00b": "a_b", "trailing. ": "trailing", "ok/naïve.txt": "ok/naïve.txt"} {
		if got := Clean(in); got != want {
			t.Errorf("%q: %q, wanted %q", in, got, want)
		}
	}
}

func TestFinding(t *testing.T) {
	a, b := newDrive(t, "Alba"), newDrive(t, "Brae")
	if len(Listen(Group)) == 0 || len(Addresses()) == 0 {
		t.Skip("no network to listen to")
	}
	go a.Run(t.Context())
	go b.Run(t.Context())
	for range 50 {
		_, x := a.Service.Device(b.id)
		_, y := b.Service.Device(a.id)
		if x && y {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Skip("this network doesn't pass multicast on")
}
