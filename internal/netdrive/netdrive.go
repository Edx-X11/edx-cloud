// Package netdrive opens drives on other computers: over WebDAV (Nextcloud, a NAS, another EDX Drive) and FTP, with
// encryption or without.
package netdrive

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"strings"
	"time"
)

// Entry is a file or folder.
type Entry struct {
	Name string
	Dir  bool
	Size int64
	Mod  time.Time
}

// Drive is one that's connected. Paths are relative, with "." for the top.
type Drive interface {
	List(ctx context.Context, p string) ([]Entry, error)
	Stat(ctx context.Context, p string) (Entry, error)
	// Open reads a file from a place in it. Size is what's left from there.
	Open(ctx context.Context, p string, from int64) (body io.ReadCloser, size int64, err error)
	Put(ctx context.Context, p string, size int64, r io.Reader) error
	Mkdir(ctx context.Context, p string) error
	Rename(ctx context.Context, from, to string) error
	// Delete is for good: these drives have no bin.
	Delete(ctx context.Context, p string) error
}

// Config is how to reach a drive.
type Config struct {
	// URL starts https:// or http:// for WebDAV, or ftp:// (encrypted if the server can), ftps:// (always encrypted).
	URL      string `json:"url"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	// Trust is the fingerprint of a certificate no authority vouches for, that the person has looked at and accepted.
	Trust string `json:"trust,omitempty"`
	// Plain allows a connection that anyone on the way can read, password too.
	Plain bool `json:"plain,omitempty"`
}

// Stranger means the server's certificate isn't vouched for by anyone.
type Stranger struct{ Fingerprint string }

func (s Stranger) Error() string {
	return "nobody vouches for that server's certificate: check that its fingerprint is " + s.Fingerprint
}

// ErrPlain means going on would send the password and files unencrypted.
var ErrPlain = errors.New("that server doesn't encrypt: anyone on the way could read your password and files")

// New makes a drive from its settings. Nothing is sent until it's used.
func New(c Config) (Drive, error) {
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || u.Host == "" {
		return nil, errors.New("that address can't be read: it should look like https://nas.local/dav or ftp://nas.local")
	}
	if u.User != nil {
		return nil, errors.New("leave the name and password out of the address")
	}
	switch u.Scheme {
	case "http":
		if !c.Plain {
			return nil, ErrPlain
		}
		return newDAV(c, u), nil
	case "https":
		return newDAV(c, u), nil
	case "ftp", "ftps":
		return newFTP(c, u), nil
	}
	return nil, errors.New("that address should start with https://, ftp:// or ftps://")
}

// Fingerprint is a certificate's SHA-256 in pairs, as browsers show it.
func Fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return strings.ReplaceAll(strings.ToUpper(fmt.Sprintf("% x", h[:])), " ", ":")
}

// verify accepts a certificate an authority vouches for, or the one that was accepted by hand.
func (c Config) verify(host string) *tls.Config {
	return &tls.Config{ServerName: host, InsecureSkipVerify: true, MinVersion: tls.VersionTLS12, VerifyConnection: func(s tls.ConnectionState) error {
		first := Fingerprint(s.PeerCertificates[0].Raw)
		if c.Trust != "" && strings.EqualFold(c.Trust, first) {
			return nil
		}
		o := x509.VerifyOptions{DNSName: host, Intermediates: x509.NewCertPool()}
		for _, x := range s.PeerCertificates[1:] {
			o.Intermediates.AddCert(x)
		}
		if _, err := s.PeerCertificates[0].Verify(o); err != nil {
			return Stranger{first}
		}
		return nil
	}}
}

var dialer = net.Dialer{Timeout: 10 * time.Second}

func escape(p string) string {
	if p == "." {
		return ""
	}
	return strings.TrimPrefix((&url.URL{Path: "/" + p}).EscapedPath(), "/")
}
