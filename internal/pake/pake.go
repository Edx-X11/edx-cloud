// Package pake lets two devices that share a short code agree on a strong key, without the code ever being sent.
//
// It is SPAKE2 (RFC 9382) over P-256. Someone listening learns nothing about the code, and someone pretending to be
// the other device gets one guess for each attempt. Both sides also mix in the certificate the connection uses, so a
// device in the middle, with a certificate of its own, ends up with the wrong key.
package pake

import (
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
)

var (
	curve = elliptic.P256()
	// The two fixed points RFC 9382 gives for P-256: nobody knows how they relate to the generator.
	mx, my = point("02886e2f97ace46e55ba9dd7242579f2993b64e16ef3dcab95afd497333d8fa12f")
	nx, ny = point("03d8bbd6c639c62937b04d997f38c3770719c629d7014d49a24b4f98baa1292b49")
)

func point(s string) (*big.Int, *big.Int) {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	x, y := elliptic.UnmarshalCompressed(curve, b)
	if x == nil {
		panic("pake: a fixed point isn't on the curve")
	}
	return x, y
}

// Side is one of the two devices.
type Side struct {
	receiver bool
	w, k     *big.Int
	mine     []byte
}

// Start begins an exchange. The receiver of the files goes first and sets receiver. It returns the message to send.
func Start(code string, receiver bool) (*Side, []byte, error) {
	h := sha256.Sum256([]byte("EDX Drive code v1\x00" + code))
	h2 := sha256.Sum256(append([]byte("EDX Drive code v1 more\x00"), h[:]...))
	n := curve.Params().N
	// 512 bits taken modulo the order is as good as even
	w := new(big.Int).Mod(new(big.Int).SetBytes(append(h[:], h2[:]...)), n)
	if w.Sign() == 0 {
		w.SetInt64(1)
	}
	k, err := rand.Int(rand.Reader, new(big.Int).Sub(n, big.NewInt(1)))
	if err != nil {
		return nil, nil, err
	}
	k.Add(k, big.NewInt(1))
	px, py := nx, ny
	if receiver {
		px, py = mx, my
	}
	gx, gy := curve.ScalarBaseMult(k.Bytes())
	bx, by := curve.ScalarMult(px, py, w.Bytes())
	x, y := curve.Add(gx, gy, bx, by)
	s := &Side{receiver: receiver, w: w, k: k, mine: elliptic.Marshal(curve, x, y)}
	return s, s.mine, nil
}

// Finish takes the other device's message and the SHA-256 of the sender's certificate as this side sees it. It
// returns the key both sides share if the code (and the certificate) were the same.
func (s *Side) Finish(theirs, cert []byte) ([]byte, error) {
	x, y := elliptic.Unmarshal(curve, theirs) // refuses points off the curve
	if x == nil {
		return nil, errors.New("the other device sent something that isn't a key")
	}
	px, py := mx, my
	if s.receiver {
		px, py = nx, ny
	}
	bx, by := curve.ScalarMult(px, py, s.w.Bytes())
	by = new(big.Int).Sub(curve.Params().P, by)
	if x.Cmp(bx) == 0 { // the same point, or its opposite: the sum would be nothing or a doubling
		return nil, errors.New("the other device sent a weak key")
	}
	x, y = curve.Add(x, y, bx, by)
	kx, ky := curve.ScalarMult(x, y, s.k.Bytes())
	if kx.Sign() == 0 && ky.Sign() == 0 {
		return nil, errors.New("the other device sent a weak key")
	}
	a, b := s.mine, theirs
	if !s.receiver {
		a, b = theirs, s.mine
	}
	h := sha256.New()
	for _, part := range [][]byte{[]byte("EDX Drive"), cert, a, b, elliptic.Marshal(curve, kx, ky), s.w.FillBytes(make([]byte, 32))} {
		var n [8]byte
		binary.LittleEndian.PutUint64(n[:], uint64(len(part)))
		h.Write(n[:])
		h.Write(part)
	}
	return h.Sum(nil), nil
}

// Proof shows knowledge of the key without showing the key. Each side uses its own label.
func Proof(key []byte, label string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(label))
	return m.Sum(nil)
}

// Check compares a proof in constant time.
func Check(key []byte, label string, proof []byte) bool {
	return hmac.Equal(Proof(key, label), proof)
}
