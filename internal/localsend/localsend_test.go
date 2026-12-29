package localsend

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"math/big"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

type device struct {
	*Service
	files map[string]string
	text  string
	ended []error
	pin   string
	no    bool
}

func newDevice(t *testing.T, name string) *device {
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	x := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, x, x, &k.PublicKey, k)
	d := &device{files: map[string]string{}}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: k}
	d.Service = New(cert, nearby.Hooks{Card: func() nearby.Card { return nearby.Card{Name: name} }, PIN: func() string { return d.pin }, On: func() bool { return true },
		Ask: func(_ context.Context, _ string, o nearby.Offer) bool {
			if o.From.ID != "" {
				t.Error("claims to know who it is")
			}
			d.text = o.Text
			return !d.no
		},
		Save: func(_, name string, _ int64, r io.Reader) error {
			b, err := io.ReadAll(r)
			d.files[name] = string(b)
			return err
		},
		Done: func(_ string, err error) { d.ended = append(d.ended, err) }})
	s := httptest.NewUnstartedServer(d.Handler())
	s.TLS = &tls.Config{Certificates: []tls.Certificate{cert}}
	s.StartTLS()
	t.Cleanup(s.Close)
	d.port = s.Listener.Addr().(*net.TCPAddr).Port
	return d
}

func TestExchange(t *testing.T) {
	a, b := newDevice(t, "Alba"), newDevice(t, "Phone")
	if err := a.register(t.Context(), peer{info: info{Port: b.port, Protocol: "https"}, ip: "127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	l := a.Devices()
	if len(l) != 1 || l[0].Name != "Phone" || !Is(l[0].ID) || len(b.Devices()) != 1 {
		t.Fatal(l)
	}
	out := func(n, s string) nearby.Out {
		return nearby.Out{Name: n, Size: int64(len(s)), Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(s)), nil }}
	}
	send := func(text, pin string, f ...nearby.Out) error {
		return a.Send(t.Context(), l[0].ID, f, text, pin, func(int64) {})
	}
	if err := send("", "", out("../a.txt", "one"), out("d/b", ""), out("c", strings.Repeat("x", 1<<20))); err != nil {
		t.Fatal(err)
	}
	if b.files["a.txt"] != "one" || len(b.files["c"]) != 1<<20 || len(b.files) != 3 || len(b.ended) != 1 || b.ended[0] != nil {
		t.Error(len(b.files), b.ended)
	}
	if err := send("hello", ""); err != nil || b.text != "hello" {
		t.Error(err, b.text)
	}
	b.pin = "1234"
	if err := send("", "", out("x", "x")); !errors.Is(err, nearby.ErrPIN) {
		t.Error(err)
	}
	if err := send("", "1234", out("x", "x")); err != nil {
		t.Error(err)
	}
	b.pin, b.no = "", true
	if err := send("", "", out("x", "x")); err == nil {
		t.Error("sent though it was declined")
	}
	// another device at the same address
	c := newDevice(t, "Crag")
	p := a.peers[b.finger]
	p.Port = c.port
	a.peers[b.finger] = p
	if send("", "", out("x", "x")) == nil {
		t.Error("sent to the wrong device")
	}
}
