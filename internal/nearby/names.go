package nearby

import (
	"net"
	"net/netip"
	"os"
	"path"
	"slices"
	"strings"
)

// Addresses are this device's IPv4 addresses on local networks. A phone app may not be allowed to ask, and passes them
// in EDX_DRIVE_ADDRS, or in a file named there after an @, which it keeps up to date.
func Addresses() []netip.Addr {
	var out []netip.Addr
	given := os.Getenv("EDX_DRIVE_ADDRS")
	if name, ok := strings.CutPrefix(given, "@"); ok {
		b, _ := os.ReadFile(name)
		given = string(b)
	}
	for _, a := range strings.Split(given, ",") {
		if ip, err := netip.ParseAddr(strings.TrimSpace(a)); err == nil && ip.Is4() {
			out = append(out, ip)
		}
	}
	if len(out) > 0 {
		return out
	}
	list, err := net.Interfaces()
	if err != nil {
		return nil
	}
	for _, i := range list {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLinkLocalUnicast() {
				out = append(out, p.Addr())
			}
		}
	}
	return out
}

// Clean makes a sent file's name safe: relative, no "..", nothing a file system would choke on.
func Clean(name string) string {
	var out []string
	for _, p := range strings.FieldsFunc(name, func(r rune) bool { return r == '/' || r == '\\' }) {
		p = strings.Map(func(r rune) rune {
			if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
				return '_'
			}
			return r
		}, p)
		p = strings.TrimRight(strings.TrimSpace(p), ". ")
		if p == "" || p == ".." {
			continue
		}
		stem, _, _ := strings.Cut(strings.ToUpper(p), ".")
		if slices.Contains([]string{"CON", "PRN", "AUX", "NUL"}, stem) || len(stem) == 4 && (strings.HasPrefix(stem, "COM") || strings.HasPrefix(stem, "LPT")) {
			p = "_" + p
		}
		for len(p) > 200 {
			ext := path.Ext(p)
			if len(ext) > 20 {
				ext = ""
			}
			p = strings.ToValidUTF8(p[:200-len(ext)], "") + ext
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		return "file"
	}
	return strings.Join(out, "/")
}
