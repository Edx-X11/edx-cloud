package drive

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// ownCert loads the certificate this device made for itself, or makes one. It covers the names and addresses the
// device has now, and is made again when it nears its end.
func ownCert(dir, name, address string, ips []netip.Addr) (tls.Certificate, error) {
	file := filepath.Join(dir, "certificate.pem")
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	if c, err := tls.LoadX509KeyPair(file, file); err == nil {
		if k, ok := c.PrivateKey.(*ecdsa.PrivateKey); ok {
			key = k // other devices know this one by its key, so it stays when the certificate is made again
		}
		if x, err := x509.ParseCertificate(c.Certificate[0]); err == nil && time.Until(x.NotAfter) > 30*24*time.Hour && (address == "" || x.VerifyHostname(address) == nil) {
			c.Leaf = x
			return c, nil
		}
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return tls.Certificate{}, err
	}
	t := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "EDX Drive on " + name, Organization: []string{"EDX Drive (made by this device)"}},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(397 * 24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, DNSNames: []string{"localhost"}, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}}
	if h, err := os.Hostname(); err == nil && !strings.ContainsAny(h, " _") {
		t.DNSNames = append(t.DNSNames, h, h+".local")
	}
	for _, a := range ips {
		t.IPAddresses = append(t.IPAddresses, a.AsSlice())
	}
	if ip := net.ParseIP(address); ip != nil {
		t.IPAddresses = append(t.IPAddresses, ip)
	} else if address != "" {
		t.DNSNames = append(t.DNSNames, address)
	}
	t.DNSNames = slices.Compact(t.DNSNames)
	der, err := x509.CreateCertificate(rand.Reader, t, t, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, err
	}
	k, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return tls.Certificate{}, err
	}
	b := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: k})...)
	if err := writePrivate(file, b); err != nil {
		return tls.Certificate{}, err
	}
	return tls.LoadX509KeyPair(file, file)
}

// fingerprint is a certificate's SHA-256 in pairs, the way browsers show it.
func fingerprint(der []byte) string {
	h := sha256.Sum256(der)
	return strings.ReplaceAll(strings.ToUpper(fmt.Sprintf("% x", h[:])), " ", ":")
}

// keeper hands out a person's own certificate, reading it again when its files change (certbot and others renew them
// in place), and this device's until there is one.
type keeper struct {
	mu        sync.Mutex
	own       tls.Certificate
	cert, key string
	loaded    *tls.Certificate
	at        time.Time
	looked    time.Time
	err       error
}

func (k *keeper) set(cert, key string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.cert, k.key, k.loaded, k.err, k.at, k.looked = cert, key, nil, nil, time.Time{}, time.Time{}
	if cert == "" {
		return nil
	}
	k.look()
	return k.err
}

func (k *keeper) look() {
	if time.Since(k.looked) < time.Minute {
		return
	}
	k.looked = time.Now()
	i, err := os.Stat(k.cert)
	if err != nil {
		k.err = errors.New("the certificate file can't be read")
		return
	}
	if k.loaded != nil && i.ModTime().Equal(k.at) {
		return
	}
	c, err := tls.LoadX509KeyPair(k.cert, k.key)
	if err != nil {
		k.err = fmt.Errorf("the certificate can't be used: %w", err)
		return // whatever was loaded before still works
	}
	k.loaded, k.at, k.err = &c, i.ModTime(), nil
}

func (k *keeper) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.cert != "" {
		k.look()
	}
	if k.loaded != nil {
		return k.loaded, nil
	}
	return &k.own, nil
}
