package qr

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

// The hashes are of codes that OpenCV's reader decoded back to the same text.
func TestKnownCodes(t *testing.T) {
	for n, want := range map[int]string{1: "7f3df0ef310c", 60: "8acd9dea5a47", 150: "c65a5d0f51ba", 250: "2f1caee59d5b", 660: "7665e9057771"} {
		m, err := Encode(("https://192.168.1.20:8443/s/" + strings.Repeat("aZ09-_", 200))[:n])
		if err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprint(m))))[:12]; got != want {
			t.Errorf("%d: %s, want %s", n, got, want)
		}
	}
	if _, err := Encode(strings.Repeat("x", 5000)); err == nil {
		t.Error("took more than fits")
	}
}
