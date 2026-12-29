package drive

import (
	"context"
	"encoding/binary"
	"net"
	"slices"
	"strings"
	"time"

	"github.com/Edx-X11/edx-cloud/internal/nearby"
)

// Shared is a drive that announces itself on the network, as NAS boxes, Macs and Linux computers do (mDNS, which
// Apple calls Bonjour).
type Shared struct {
	Kind string `json:"kind"` // smb, https, http or ftp
	Name string `json:"name"`
	IP   string `json:"ip"`
	Port int    `json:"port"`
	Path string `json:"path,omitempty"`
}

var sharing = map[string]string{"_smb._tcp.local": "smb", "_webdavs._tcp.local": "https", "_webdav._tcp.local": "http", "_ftp._tcp.local": "ftp"}

// question asks, in one packet, who has any of those.
func question() []byte {
	b := []byte{0, 0, 0, 0, 0, byte(len(sharing)), 0, 0, 0, 0, 0, 0}
	for n := range sharing {
		for _, l := range strings.Split(n, ".") {
			b = append(append(b, byte(len(l))), l...)
		}
		b = append(b, 0, 0, 12, 0x80, 1) // PTR, and answer me alone
	}
	return b
}

// name reads a DNS name, which may point back into the packet.
func name(b []byte, at int) (labels []string, next int, ok bool) {
	next = -1
	for hops := 0; hops < 40; hops++ {
		if at >= len(b) {
			return nil, 0, false
		}
		n := int(b[at])
		switch {
		case n == 0:
			if next < 0 {
				next = at + 1
			}
			return labels, next, true
		case n&0xc0 == 0xc0:
			if at+1 >= len(b) {
				return nil, 0, false
			}
			if next < 0 {
				next = at + 2
			}
			at = n&0x3f<<8 | int(b[at+1])
		case n&0xc0 != 0 || at+1+n > len(b):
			return nil, 0, false
		default:
			labels = append(labels, string(b[at+1:at+1+n]))
			at += 1 + n
		}
	}
	return nil, 0, false
}

func parseShared(b []byte, ip string) []Shared {
	if len(b) < 12 || b[2]&0x80 == 0 {
		return nil
	}
	n := func(i int) int { return int(binary.BigEndian.Uint16(b[i:])) }
	at := 12
	for range n(4) {
		_, next, ok := name(b, at)
		if !ok {
			return nil
		}
		at = next + 4
	}
	ports, paths := map[string]int{}, map[string]string{}
	var out []Shared
	var full []string
	for range n(6) + n(8) + n(10) {
		who, next, ok := name(b, at)
		if !ok || next+10 > len(b) {
			break
		}
		kind, size := n(next), n(next+8)
		data := next + 10
		if at = data + size; at > len(b) {
			break
		}
		key := strings.ToLower(strings.Join(who, "."))
		switch kind {
		case 12: // PTR: somebody who has one
			l, _, ok := name(b, data)
			if k := sharing[key]; ok && k != "" && len(l) > 1 && len(out) < 50 {
				out = append(out, Shared{Kind: k, Name: nearby.Tidy(nearby.Card{Name: l[0]}).Name, IP: ip})
				full = append(full, strings.ToLower(strings.Join(l, ".")))
			}
		case 33: // SRV: on which port
			if size > 6 {
				ports[key] = n(data + 4)
			}
		case 16: // TXT: and where
			for i := data; i < at; {
				e := min(at, i+1+int(b[i]))
				if v, ok := strings.CutPrefix(string(b[i+1:e]), "path="); ok && len(v) < 200 {
					paths[key] = v
				}
				i = e
			}
		}
	}
	for i := range out {
		out[i].Port, out[i].Path = ports[full[i]], paths[full[i]]
		if out[i].Port == 0 {
			out[i].Port = map[string]int{"smb": 445, "https": 443, "http": 80, "ftp": 21}[out[i].Kind]
		}
	}
	return out
}

// findNAS asks the local networks, and gathers answers until the context ends.
func findNAS(ctx context.Context) []Shared {
	to := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	found := make(chan Shared, 100)
	n := 0
	for _, a := range nearby.Addresses() {
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: a.AsSlice()})
		if err != nil {
			continue
		}
		n++
		go func() {
			defer c.Close()
			b := make([]byte, 9000)
			for again := time.Now(); ctx.Err() == nil; {
				if !time.Now().Before(again) {
					c.WriteToUDP(question(), to)
					again = time.Now().Add(time.Second)
				}
				c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
				k, from, err := c.ReadFromUDP(b)
				if err != nil {
					continue
				}
				for _, s := range parseShared(b[:k], from.IP.String()) {
					select {
					case found <- s:
					default:
					}
				}
			}
		}()
	}
	out := []Shared{}
	if n == 0 {
		return out
	}
	for {
		select {
		case s := <-found:
			if !slices.Contains(out, s) {
				out = append(out, s)
			}
		case <-ctx.Done():
			slices.SortFunc(out, func(a, b Shared) int {
				return strings.Compare(strings.ToLower(a.Name)+a.Kind, strings.ToLower(b.Name)+b.Kind)
			})
			return out
		}
	}
}
