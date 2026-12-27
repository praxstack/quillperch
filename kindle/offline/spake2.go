package main

import (
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/big"
)

// SPAKE2 from RFC 9382, suite P256-SHA256-HKDF-HMAC. Two devices that know the
// same short code agree on a strong key. Someone listening learns nothing to
// test guesses against, and someone taking part can test one guess each time.
//
// The first side is A in the RFC and dials. The second side is B.

var errSpake = errors.New("the key exchange failed")

var spakeCurve = elliptic.P256()

func spakePoint(compressed string) (x, y *big.Int) {
	raw, err := hex.DecodeString(compressed)
	if err == nil {
		x, y = elliptic.UnmarshalCompressed(spakeCurve, raw)
	}
	if x == nil {
		panic("bad SPAKE2 constant")
	}
	return x, y
}

// The points M and N of RFC 9382, section 6.
const spakeM = "02886e2f97ace46e55ba9dd7242579f2993b64e16ef3dcab95afd497333d8fa12f"
const spakeN = "03d8bbd6c639c62937b04d997f38c3770719c629d7014d49a24b4f98baa1292b49"

type spake struct {
	first         bool
	idA, idB      string
	w, own        *big.Int // the code as a number, and this side's one-time secret
	share         []byte   // what this side sends
	key, mac, his []byte   // the shared key and the two confirmation keys
	transcript    []byte
}

func scalar(k *big.Int) []byte { return k.FillBytes(make([]byte, 32)) }

func blind(first bool) (x, y *big.Int) {
	if first {
		return spakePoint(spakeM)
	}
	return spakePoint(spakeN)
}

func newSpake(first bool, idA, idB string, w *big.Int) (*spake, error) {
	// From 1 to the group order minus 1.
	own, err := rand.Int(rand.Reader, new(big.Int).Sub(spakeCurve.Params().N, big.NewInt(1)))
	if err != nil {
		return nil, errSpake
	}
	return spakeWith(first, idA, idB, w, own.Add(own, big.NewInt(1))), nil
}

func spakeWith(first bool, idA, idB string, w, own *big.Int) *spake {
	mx, my := blind(first)
	bx, by := spakeCurve.ScalarMult(mx, my, scalar(w))
	ox, oy := spakeCurve.ScalarBaseMult(scalar(own))
	x, y := spakeCurve.Add(bx, by, ox, oy)
	return &spake{first: first, idA: idA, idB: idB, w: w, own: own, share: elliptic.Marshal(spakeCurve, x, y)}
}

// finish takes the other side's share. Bound is extra data that both sides must
// agree on, or their confirmations do not match.
func (s *spake) finish(share, bound []byte) error {
	// Unmarshal refuses every point that is not on the curve.
	px, py := elliptic.Unmarshal(spakeCurve, share)
	if px == nil {
		return errSpake
	}
	bx, by := blind(!s.first)
	bx, by = spakeCurve.ScalarMult(bx, by, scalar(s.w))
	by.Sub(spakeCurve.Params().P, by)
	kx, ky := spakeCurve.Add(px, py, bx, by)
	if kx.Sign() == 0 && ky.Sign() == 0 {
		return errSpake
	}
	kx, ky = spakeCurve.ScalarMult(kx, ky, scalar(s.own))
	shareA, shareB := s.share, share
	if !s.first {
		shareA, shareB = share, s.share
	}
	var tt []byte
	for _, part := range [][]byte{[]byte(s.idA), []byte(s.idB), shareA, shareB, elliptic.Marshal(spakeCurve, kx, ky), scalar(s.w)} {
		tt = append(binary.LittleEndian.AppendUint64(tt, uint64(len(part))), part...)
	}
	sum := sha256.Sum256(tt)
	s.transcript, s.key = tt, sum[:16]
	confirm := hkdf32(sum[16:], append([]byte("ConfirmationKeys"), bound...))
	s.mac, s.his = confirm[:16], confirm[16:]
	if !s.first {
		s.mac, s.his = s.his, s.mac
	}
	return nil
}

func (s *spake) confirmation() []byte { return hmac256(s.mac, s.transcript) }

func (s *spake) confirmed(theirs []byte) bool {
	return s.transcript != nil && subtle.ConstantTimeCompare(hmac256(s.his, s.transcript), theirs) == 1
}

func hmac256(key, data []byte) []byte {
	m := hmac.New(sha256.New, key)
	m.Write(data)
	return m.Sum(nil)
}

// hkdf32 is HKDF-SHA256 with no salt and one block of output (RFC 5869).
func hkdf32(secret, info []byte) []byte {
	return hmac256(hmac256(make([]byte, 32), secret), append(info[:len(info):len(info)], 1))
}
