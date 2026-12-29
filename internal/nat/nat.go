// Package nat asks the home router to forward a port to this computer, so it can be reached from the internet.
// It speaks UPnP (most home routers), and NAT-PMP (Apple's, and many running miniupnpd).
package nat

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Mapping is a forwarded port.
type Mapping struct {
	Via      string // "UPnP" or "NAT-PMP"
	Public   netip.Addr
	External int
	Internal int
	router   router
}

type router interface {
	name() string
	add(ctx context.Context, external, internal int, life time.Duration) (int, error)
	remove(ctx context.Context, external, internal int) error
	public(ctx context.Context) (netip.Addr, error)
}

// Life is how long a router is asked to keep the port open. Renew well before it runs out, so that a computer that
// vanishes doesn't leave the port open for good.
const Life = time.Hour

var ssdp = "239.255.255.250:1900"

// Open forwards an external port (tried first as asked, then a few others) to internal on this computer.
func Open(ctx context.Context, external, internal int) (*Mapping, error) {
	var problems []string
	for _, find := range []func(context.Context) (router, error){findUPnP, findPMP} {
		r, err := find(ctx)
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		for i := 0; i < 6; i++ {
			got, err := r.add(ctx, external+i, internal, Life)
			if err != nil {
				if i == 5 || ctx.Err() != nil || !taken(err) {
					problems = append(problems, r.name()+": "+err.Error())
					break
				}
				continue
			}
			m := &Mapping{Via: r.name(), External: got, Internal: internal, router: r}
			m.Public, _ = r.public(ctx)
			return m, nil
		}
	}
	return nil, errors.New(strings.Join(problems, "; "))
}

// Renew keeps the port open for another [Life].
func (m *Mapping) Renew(ctx context.Context) error {
	got, err := m.router.add(ctx, m.External, m.Internal, Life)
	if err == nil {
		m.External = got
		if a, err := m.router.public(ctx); err == nil {
			m.Public = a
		}
	}
	return err
}

// Close stops forwarding.
func (m *Mapping) Close(ctx context.Context) error {
	return m.router.remove(ctx, m.External, m.Internal)
}

// Shared says whether the router's own address isn't a public one: the internet provider has put many homes behind
// one address (CGNAT), or there are two routers. Forwarding then can't reach past the first.
func (m *Mapping) Shared() bool {
	return m.Public.IsValid() && !Public(m.Public)
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

// Public says whether an address can be reached from the internet.
func Public(a netip.Addr) bool {
	a = a.Unmap()
	return a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

// ----------------------------------------------------------------------------------------------- UPnP

type upnp struct {
	control, service string
	local            string
}

func (u *upnp) name() string { return "UPnP" }

var plain = &http.Client{Timeout: 6 * time.Second, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func findUPnP(ctx context.Context) (router, error) {
	to, err := net.ResolveUDPAddr("udp4", ssdp)
	if err != nil {
		return nil, err
	}
	c, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	for _, st := range []string{"urn:schemas-upnp-org:device:InternetGatewayDevice:1", "urn:schemas-upnp-org:device:InternetGatewayDevice:2",
		"urn:schemas-upnp-org:service:WANIPConnection:1", "upnp:rootdevice"} {
		c.WriteToUDP([]byte("M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: "+st+"\r\n\r\n"), to)
	}
	end := time.Now().Add(3 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(end) {
		end = d
	}
	c.SetReadDeadline(end)
	tried := map[string]bool{}
	buf := make([]byte, 4096)
	for {
		n, from, err := c.ReadFromUDP(buf)
		if err != nil {
			return nil, errors.New("no UPnP router answered")
		}
		loc := header(string(buf[:n]), "location")
		if loc == "" || tried[loc] {
			continue
		}
		tried[loc] = true
		// only the device that answered may say where it is: a stray packet can't send us elsewhere
		if u, err := url.Parse(loc); err != nil || u.Scheme != "http" || u.Hostname() != from.IP.String() {
			continue
		}
		if r, err := describe(ctx, loc); err == nil {
			return r, nil
		}
	}
}

func header(msg, name string) string {
	for _, l := range strings.Split(msg, "\n") {
		k, v, ok := strings.Cut(l, ":")
		if ok && strings.EqualFold(strings.TrimSpace(k), name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

type device struct {
	Services []struct {
		Type    string `xml:"serviceType"`
		Control string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Devices []device `xml:"deviceList>device"`
}

func describe(ctx context.Context, loc string) (router, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", loc, nil)
	if err != nil {
		return nil, err
	}
	res, err := plain.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var d struct {
		Base   string `xml:"URLBase"`
		Device device `xml:"device"`
	}
	if err := xml.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&d); err != nil {
		return nil, err
	}
	base, _ := url.Parse(loc)
	host := base.Host
	if b, err := url.Parse(d.Base); err == nil && d.Base != "" && b.Hostname() == base.Hostname() {
		base = b
	}
	var look func(device) *upnp
	look = func(d device) *upnp {
		for _, s := range d.Services {
			if strings.Contains(s.Type, ":WANIPConnection:") || strings.Contains(s.Type, ":WANPPPConnection:") {
				if c, err := base.Parse(s.Control); err == nil && c.Hostname() == base.Hostname() {
					return &upnp{control: c.String(), service: s.Type}
				}
			}
		}
		for _, k := range d.Devices {
			if u := look(k); u != nil {
				return u
			}
		}
		return nil
	}
	u := look(d.Device)
	if u == nil {
		return nil, errors.New("not a router")
	}
	// this computer's address as the router sees it
	c, err := net.Dial("udp4", host)
	if err != nil {
		return nil, err
	}
	u.local = c.LocalAddr().(*net.UDPAddr).IP.String()
	c.Close()
	return u, nil
}

type fault struct {
	code int
	text string
}

func (f fault) Error() string { return fmt.Sprintf("the router said no (%d %s)", f.code, f.text) }

// taken: another device has the port, or the router wants a different one.
func taken(err error) bool {
	var f fault
	return errors.As(err, &f) && (f.code == 718 || f.code == 724 || f.code == 501)
}

func (u *upnp) call(ctx context.Context, action string, args ...string) (string, error) {
	var b bytes.Buffer
	fmt.Fprintf(&b, `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%s xmlns:u="%s">`, action, u.service)
	for i := 0; i+1 < len(args); i += 2 {
		fmt.Fprintf(&b, "<%s>", args[i])
		xml.EscapeText(&b, []byte(args[i+1]))
		fmt.Fprintf(&b, "</%s>", args[i])
	}
	fmt.Fprintf(&b, "</u:%s></s:Body></s:Envelope>", action)
	req, err := http.NewRequestWithContext(ctx, "POST", u.control, &b)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header["SOAPAction"] = []string{`"` + u.service + "#" + action + `"`} // some routers mind the capitals
	res, err := plain.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if res.StatusCode != 200 {
		code, _ := strconv.Atoi(element(body, "errorCode"))
		return "", fault{code, element(body, "errorDescription")}
	}
	return string(body), nil
}

func element(doc []byte, name string) string {
	d := xml.NewDecoder(bytes.NewReader(doc))
	for {
		t, err := d.Token()
		if err != nil {
			return ""
		}
		if s, ok := t.(xml.StartElement); ok && s.Name.Local == name {
			var v string
			d.DecodeElement(&v, &s)
			return strings.TrimSpace(v)
		}
	}
}

func (u *upnp) add(ctx context.Context, external, internal int, life time.Duration) (int, error) {
	args := func(secs int) []string {
		return []string{"NewRemoteHost", "", "NewExternalPort", strconv.Itoa(external), "NewProtocol", "TCP", "NewInternalPort", strconv.Itoa(internal),
			"NewInternalClient", u.local, "NewEnabled", "1", "NewPortMappingDescription", "EDX Drive", "NewLeaseDuration", strconv.Itoa(secs)}
	}
	_, err := u.call(ctx, "AddPortMapping", args(int(life.Seconds()))...)
	var f fault
	if errors.As(err, &f) && (f.code == 725 || f.code == 402) { // only keeps ports open for good
		_, err = u.call(ctx, "AddPortMapping", args(0)...)
	}
	return external, err
}

func (u *upnp) remove(ctx context.Context, external, _ int) error {
	_, err := u.call(ctx, "DeletePortMapping", "NewRemoteHost", "", "NewExternalPort", strconv.Itoa(external), "NewProtocol", "TCP")
	return err
}

func (u *upnp) public(ctx context.Context) (netip.Addr, error) {
	s, err := u.call(ctx, "GetExternalIPAddress")
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.ParseAddr(element([]byte(s), "NewExternalIPAddress"))
}

// --------------------------------------------------------------------------------------------- NAT-PMP

type pmp struct{ gateway string }

func (p *pmp) name() string { return "NAT-PMP" }

var pmpPort = "5351"

func findPMP(ctx context.Context) (router, error) {
	for _, g := range gateways() {
		p := &pmp{net.JoinHostPort(g, pmpPort)}
		if _, err := p.public(ctx); err == nil {
			return p, nil
		}
	}
	return nil, errors.New("no NAT-PMP router answered")
}

// gateways guesses the router's address: Linux says, and elsewhere it's nearly always the first or last address of
// the network this computer is on.
var gateways = func() []string {
	var out []string
	if b, err := os.ReadFile("/proc/net/route"); err == nil {
		for _, l := range strings.Split(string(b), "\n")[1:] {
			f := strings.Fields(l)
			if len(f) > 2 && f[1] == "00000000" {
				if v, err := strconv.ParseUint(f[2], 16, 32); err == nil && v != 0 {
					out = append(out, net.IPv4(byte(v), byte(v>>8), byte(v>>16), byte(v>>24)).String())
				}
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	c, err := net.Dial("udp4", "192.0.2.1:9") // sends nothing: it only asks which address would be used
	if err != nil {
		return nil
	}
	defer c.Close()
	ip := c.LocalAddr().(*net.UDPAddr).IP.To4()
	if ip == nil || !ip.IsPrivate() {
		return nil
	}
	return []string{net.IPv4(ip[0], ip[1], ip[2], 1).String(), net.IPv4(ip[0], ip[1], ip[2], 254).String()}
}

func (p *pmp) ask(ctx context.Context, msg []byte, size int) ([]byte, error) {
	c, err := net.Dial("udp4", p.gateway)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	buf := make([]byte, 64)
	for wait := 250 * time.Millisecond; wait <= time.Second; wait *= 2 {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if _, err := c.Write(msg); err != nil {
			return nil, err
		}
		c.SetReadDeadline(time.Now().Add(wait))
		n, err := c.Read(buf)
		if err != nil {
			continue
		}
		if n < 4 || buf[1] != msg[1]|128 {
			continue
		}
		if code := binary.BigEndian.Uint16(buf[2:]); code != 0 {
			return nil, fmt.Errorf("the router said no (NAT-PMP %d)", code)
		}
		if n >= size {
			return buf[:n], nil
		}
	}
	return nil, errors.New("the router didn't answer")
}

func (p *pmp) public(ctx context.Context) (netip.Addr, error) {
	b, err := p.ask(ctx, []byte{0, 0}, 12)
	if err != nil {
		return netip.Addr{}, err
	}
	return netip.AddrFrom4([4]byte(b[8:12])), nil
}

func (p *pmp) mapPort(ctx context.Context, external, internal int, secs uint32) (int, error) {
	m := make([]byte, 12)
	m[1] = 2 // TCP
	binary.BigEndian.PutUint16(m[4:], uint16(internal))
	binary.BigEndian.PutUint16(m[6:], uint16(external))
	binary.BigEndian.PutUint32(m[8:], secs)
	b, err := p.ask(ctx, m, 16)
	if err != nil {
		return 0, err
	}
	return int(binary.BigEndian.Uint16(b[10:])), nil
}

func (p *pmp) add(ctx context.Context, external, internal int, life time.Duration) (int, error) {
	return p.mapPort(ctx, external, internal, uint32(life.Seconds()))
}

func (p *pmp) remove(ctx context.Context, _, internal int) error {
	_, err := p.mapPort(ctx, 0, internal, 0)
	return err
}
