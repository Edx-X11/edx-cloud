package pake

import (
	"bytes"
	"testing"
)

func exchange(t *testing.T, a, b string, certA, certB []byte) ([]byte, []byte) {
	t.Helper()
	r, m1, err := Start(a, true)
	if err != nil {
		t.Fatal(err)
	}
	s, m2, err := Start(b, false)
	if err != nil {
		t.Fatal(err)
	}
	k1, err := r.Finish(m2, certA)
	if err != nil {
		t.Fatal(err)
	}
	k2, err := s.Finish(m1, certB)
	if err != nil {
		t.Fatal(err)
	}
	return k1, k2
}

func TestSameCodeSameKey(t *testing.T) {
	c := []byte("cert")
	for i := 0; i < 20; i++ {
		a, b := exchange(t, "42-amber-otter", "42-amber-otter", c, c)
		if !bytes.Equal(a, b) {
			t.Fatal("keys differ")
		}
		if !Check(a, "sender", Proof(b, "sender")) || Check(a, "sender", Proof(b, "receiver")) {
			t.Fatal("proofs")
		}
	}
	a, _ := exchange(t, "1-a-b", "1-a-b", c, c)
	b, _ := exchange(t, "1-a-b", "1-a-b", c, c)
	if bytes.Equal(a, b) {
		t.Fatal("each exchange has a key of its own")
	}
}

func TestWrongCodeOrCertificate(t *testing.T) {
	a, b := exchange(t, "42-amber-otter", "42-amber-olive", []byte("c"), []byte("c"))
	if bytes.Equal(a, b) {
		t.Fatal("a wrong code gave the right key")
	}
	a, b = exchange(t, "42-amber-otter", "42-amber-otter", []byte("the real one"), []byte("the middle one"))
	if bytes.Equal(a, b) {
		t.Fatal("a device in the middle wasn't noticed")
	}
}

func TestBadPoints(t *testing.T) {
	s, mine, _ := Start("1-a-b", false)
	for _, p := range [][]byte{nil, {0}, make([]byte, 65), append([]byte{4}, bytes.Repeat([]byte{7}, 64)...)} {
		if _, err := s.Finish(p, nil); err == nil {
			t.Fatalf("took %x", p)
		}
	}
	_ = mine
}

func TestCodes(t *testing.T) {
	if len(words) != 256 {
		t.Fatalf("%d words", len(words))
	}
	seen := map[string]bool{}
	for _, w := range words {
		if seen[w] {
			t.Fatalf("%s twice", w)
		}
		seen[w] = true
	}
	for i := 0; i < 100; i++ {
		c, n, err := NewCode()
		if err != nil {
			t.Fatal(err)
		}
		back, m, err := Tidy(c)
		if err != nil || back != c || m != n {
			t.Fatal(c, back, err)
		}
	}
	if c, _, err := Tidy("  42 Amber  OTTER "); err != nil || c != "42-amber-otter" {
		t.Fatal(c, err)
	}
	for _, bad := range []string{"", "amber-otter", "42", "1234-a-b", "4-a", "../../x"} {
		if _, _, err := Tidy(bad); err == nil {
			t.Fatal(bad)
		}
	}
}
