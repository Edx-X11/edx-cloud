package nat

import (
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeRouter answers UPnP like a home router: port 8443 is somebody else's, and leases aren't supported.
func fakeRouter(t *testing.T, public string) map[string]string {
	ports := map[string]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("/desc.xml", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device><deviceType>urn:schemas-upnp-org:device:InternetGatewayDevice:1</deviceType>
<deviceList><device><deviceList><device><serviceList><service><serviceType>urn:schemas-upnp-org:service:WANIPConnection:1</serviceType><controlURL>/ctl</controlURL></service></serviceList></device></deviceList></device></deviceList></device></root>`)
	})
	mux.HandleFunc("/ctl", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		no := func(code int) {
			w.WriteHeader(500)
			fmt.Fprintf(w, `<s:Envelope xmlns:s="x"><s:Body><s:Fault><detail><UPnPError><errorCode>%d</errorCode><errorDescription>No</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`, code)
		}
		port := element(b, "NewExternalPort")
		switch {
		case strings.Contains(r.Header.Get("SOAPAction"), "#AddPortMapping"):
			if port == "8443" {
				no(718)
			} else if element(b, "NewLeaseDuration") != "0" {
				no(725)
			} else {
				ports[port] = element(b, "NewInternalClient") + ":" + element(b, "NewInternalPort")
				io.WriteString(w, "<ok/>")
			}
		case strings.Contains(r.Header.Get("SOAPAction"), "#DeletePortMapping"):
			delete(ports, port)
			io.WriteString(w, "<ok/>")
		default:
			fmt.Fprintf(w, `<s:Envelope xmlns:s="x"><s:Body><r><NewExternalIPAddress>%s</NewExternalIPAddress></r></s:Body></s:Envelope>`, public)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { u.Close() })
	old := ssdp
	ssdp = u.LocalAddr().String()
	t.Cleanup(func() { ssdp = old })
	go func() {
		b := make([]byte, 2048)
		for {
			n, from, err := u.ReadFromUDP(b)
			if err != nil {
				return
			}
			if strings.HasPrefix(string(b[:n]), "M-SEARCH") {
				u.WriteToUDP([]byte("HTTP/1.1 200 OK\r\nLocation: http://10.9.9.9/elsewhere\r\n\r\n"), from) // not its own address: ignored
				u.WriteToUDP([]byte("HTTP/1.1 200 OK\r\nLOCATION: "+srv.URL+"/desc.xml\r\n\r\n"), from)
			}
		}
	}()
	return ports
}

func TestUPnP(t *testing.T) {
	ports := fakeRouter(t, "81.2.69.142")
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	m, err := Open(ctx, 8443, 8443)
	if err != nil {
		t.Fatal(err)
	}
	if m.External != 8444 || ports["8444"] != "127.0.0.1:8443" || m.Via != "UPnP" {
		t.Fatalf("%+v %v", m, ports)
	}
	if m.Shared() || m.Public.String() != "81.2.69.142" {
		t.Fatal(m.Public)
	}
	if err := m.Renew(ctx); err != nil {
		t.Fatal(err)
	}
	if err := m.Close(ctx); err != nil || len(ports) != 0 {
		t.Fatal(err, ports)
	}
}

func TestBehindAnotherRouter(t *testing.T) {
	fakeRouter(t, "100.72.1.9")
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	m, err := Open(ctx, 9000, 9000)
	if err != nil || !m.Shared() {
		t.Fatal(err, m)
	}
}

func TestNATPMP(t *testing.T) {
	u, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer u.Close()
	var mapped atomic.Int32
	first := true
	go func() {
		b := make([]byte, 64)
		for {
			n, from, err := u.ReadFromUDP(b)
			if err != nil {
				return
			}
			if first { // lose a packet: it has to ask again
				first = false
				continue
			}
			if n == 2 {
				u.WriteToUDP([]byte{0, 128, 0, 0, 0, 0, 0, 1, 81, 2, 69, 142}, from)
				continue
			}
			r := make([]byte, 16)
			r[1] = 130
			copy(r[8:], b[4:6])
			if binary.BigEndian.Uint32(b[8:]) == 0 {
				mapped.Store(0)
			} else {
				mapped.Store(40000)
				binary.BigEndian.PutUint16(r[10:], 40000)
			}
			copy(r[12:], b[8:12])
			u.WriteToUDP(r, from)
		}
	}()
	oldP, oldG, oldS := pmpPort, gateways, ssdp
	defer func() { pmpPort, gateways, ssdp = oldP, oldG, oldS }()
	_, pmpPort, _ = net.SplitHostPort(u.LocalAddr().String())
	gateways = func() []string { return []string{"127.0.0.1"} }
	quiet, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	defer quiet.Close()
	ssdp = quiet.LocalAddr().String()
	ctx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	m, err := Open(ctx, 8443, 8443)
	if err != nil {
		t.Fatal(err)
	}
	if m.Via != "NAT-PMP" || m.External != 40000 || m.Public.String() != "81.2.69.142" {
		t.Fatalf("%+v", m)
	}
	if err := m.Close(ctx); err != nil || mapped.Load() != 0 {
		t.Fatal(err, mapped.Load())
	}
}

func TestPublic(t *testing.T) {
	for a, want := range map[string]bool{"8.8.8.8": true, "10.0.0.1": false, "192.168.1.1": false, "100.64.0.1": false, "100.128.0.1": true, "::1": false, "fe80::1": false, "fd00::1": false, "2a00::1": true, "::ffff:10.0.0.1": false} {
		if Public(netip.MustParseAddr(a)) != want {
			t.Error(a)
		}
	}
}
