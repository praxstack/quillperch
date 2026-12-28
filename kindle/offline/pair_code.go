package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha512"
	"crypto/x509"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Pairing with a short code. The Mac shows the code, a person types it on the
// reader and the reader dials the Mac. docs/SYNC.md describes the messages.
//
// A code is a host part and a secret. The host part is the Mac's place in the
// network both devices are on, so the reader knows which one address to dial.
const pairPort = "9445"
const secretDigits = 6
const maxCodeDigits = 8 + secretDigits
const pairVersion = 1
const maxPairMessage = 4096

// A pairing on disk carries this mark until both devices have used it. One that
// was cut short is removed at the next start. Any build's unpair removes it.
const unprovenMark = ".new-pairing"

// The reader's two requests over the new pairing. The first asks whether it
// works. The second says that it is final on the reader.
const pairProbe = "/v2/sync/pairing"
const pairFinal = "/v2/sync/paired"

var errPaired = errors.New("already paired")

// hostDigits is how many digits the largest host number of a network needs.
func hostDigits(bits int) int { return len(strconv.FormatUint(1<<(32-bits)-1, 10)) }

func pairable(link netip.Prefix) bool {
	return link.Addr().Is4() && link.Bits() >= 8 && link.Bits() <= 30
}

func newSecret() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", errPeer
	}
	return fmt.Sprintf("%0*d", secretDigits, n), nil
}

func ipNumber(a netip.Addr) uint32 { b := a.As4(); return binary.BigEndian.Uint32(b[:]) }

// pairCode is what the Mac shows for one of its addresses.
func pairCode(link netip.Prefix, secret string) string {
	host := ipNumber(link.Addr()) & (1<<(32-link.Bits()) - 1)
	return fmt.Sprintf("%0*d", hostDigits(link.Bits()), host) + secret
}

// readCode finds the addresses a code can mean on this device's own networks.
// There is one unless the device is on two networks of the same size.
func readCode(code string, links []netip.Prefix) (targets []netip.Addr, secret string) {
	if len(code) <= secretDigits || len(code) > maxCodeDigits || strings.Trim(code, "0123456789") != "" {
		return nil, ""
	}
	cut := len(code) - secretDigits
	host, _ := strconv.ParseUint(code[:cut], 10, 32)
	for _, link := range links {
		size := uint64(1) << (32 - link.Bits())
		// The first and the last number of a network belong to no device.
		if !pairable(link) || hostDigits(link.Bits()) != cut || host == 0 || host >= size-1 {
			continue
		}
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], ipNumber(link.Masked().Addr())|uint32(host))
		if at := netip.AddrFrom4(b); at != link.Addr() {
			targets = append(targets, at)
		}
	}
	return targets, code[cut:]
}

// codeNumber turns the secret into the number SPAKE2 works with. The RFC
// suggests a slow hash, to protect a stolen verifier. Nothing is stored here
// and nothing sent can be tested offline, so a plain hash is enough.
func codeNumber(secret string) *big.Int {
	sum := sha512.Sum512([]byte("Quillperch pairing code 1\x00" + secret))
	return new(big.Int).Mod(new(big.Int).SetBytes(sum[:]), spakeCurve.Params().N)
}

// boundCards ties both certificates to the key exchange. If anyone swapped one
// on the way, the two confirmations do not match.
func boundCards(reader, mac string) []byte {
	a, errA := hex.DecodeString(reader)
	b, errB := hex.DecodeString(mac)
	if errA != nil || errB != nil || len(a) != 32 || len(b) != 32 {
		panic("bad fingerprint")
	}
	return append(append([]byte("Quillperch pairing 1"), a...), b...)
}

// pairMessage is every message of the exchange. Each uses some of the fields.
type pairMessage struct {
	V       int    `json:"v"`
	Card    string `json:"card,omitempty"`
	Share   []byte `json:"share,omitempty"`
	Confirm []byte `json:"confirm,omitempty"`
	Box     []byte `json:"box,omitempty"`
	Error   string `json:"error,omitempty"`
	Left    int    `json:"left,omitempty"`
}

func sendPair(w io.Writer, m pairMessage) error {
	m.V = pairVersion
	data := encoded(m)
	if len(data) > maxPairMessage {
		return errPeer
	}
	_, err := w.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(data))), data...))
	return err
}

// receivePair refuses a large message before it takes any memory.
func receivePair(r io.Reader) (m pairMessage, err error) {
	var size [2]byte
	if _, err = io.ReadFull(r, size[:]); err != nil {
		return m, errPeer
	}
	n := binary.BigEndian.Uint16(size[:])
	if n == 0 || n > maxPairMessage {
		return m, errPeer
	}
	data := make([]byte, n)
	if _, err = io.ReadFull(r, data); err != nil || json.Unmarshal(data, &m) != nil {
		return pairMessage{}, errPeer
	}
	return m, nil
}

// sealer encrypts the one message sent under the agreed key. The key is used
// once, so the counter can stay at zero.
func sealer(s *spake) cipher.AEAD {
	block, err := aes.NewCipher(hkdf32(s.key, []byte("Quillperch pairing addresses 1")))
	if err != nil {
		panic(err)
	}
	box, err := cipher.NewGCM(block)
	if err != nil {
		panic(err)
	}
	return box
}

func seal(s *spake, list []string) []byte {
	box := sealer(s)
	return box.Seal(nil, make([]byte, box.NonceSize()), []byte(strings.Join(list, "\n")), nil)
}

func unseal(s *spake, data []byte) []string {
	box := sealer(s)
	plain, err := box.Open(nil, make([]byte, box.NonceSize()), data, nil)
	if err != nil {
		return nil
	}
	list := strings.Fields(string(plain))
	if clean := cleanAddresses(list); len(clean) == len(list) {
		return clean
	}
	return nil
}

// readCard checks the other side's certificate. The clock is the one problem a
// person can solve, so it is told apart.
func readCard(card, role string) (*x509.Certificate, string) {
	if c, err := certificate([]byte(card), role); err == nil {
		return c, ""
	}
	if block, _ := pem.Decode([]byte(card)); block != nil {
		if c, err := x509.ParseCertificate(block.Bytes); err == nil && (time.Now().Before(c.NotBefore) || time.Now().After(c.NotAfter)) {
			return nil, "clock"
		}
	}
	return nil, "bad"
}

// occupied reports whether a private folder holds an identity or anything else
// that pairing must not touch.
func occupied(home string) bool {
	_, err := os.Lstat(home)
	return !os.IsNotExist(err) && !onlyCopies(home)
}

// settlePairing removes a pairing that was cut short before both sides had used
// it, for example by a flat battery. It touches no other.
func settlePairing(home string) bool {
	if !privateHome(home) {
		return false
	}
	_, err := os.Lstat(filepath.Join(home, unprovenMark))
	return err == nil && forgetPeer(home) == nil
}

// storePairing keeps exactly what pairing over SSH keeps, marked as unproven.
// If any step fails, nothing stays.
func storePairing(home, role string, own identity, card, expected string, addresses []string) (err error) {
	if err := pairingAccess(); err != nil {
		return err
	}
	if occupied(home) {
		return errPaired
	}
	if emptyHome(home) != nil {
		return errSave
	}
	defer func() {
		if err != nil {
			_ = forgetPeer(home)
		}
	}()
	if exclusive(filepath.Join(home, unprovenMark), []byte("unproven\n")) != nil || own.save(home) != nil ||
		enrollCard(home, role, []byte(card), expected) != nil ||
		(role == readerName && saveAddresses(home, addresses) != nil) {
		return errSave
	}
	if _, err = loadPeer(home, role); err != nil {
		return errSave
	}
	return nil
}

// provePairing removes the mark. From then on the pairing is like any other.
func provePairing(home string) error {
	if os.Remove(filepath.Join(home, unprovenMark)) != nil {
		return errSave
	}
	dir, err := os.Open(home)
	if err != nil {
		return errSave
	}
	return errors.Join(syncFolder(dir), dir.Close())
}

// usePairing asks the Mac whether the new pairing works. An answer shows that
// both sides hold the right key and certificate and that the Mac is listening.
// The answer can be lost, so the Mac does not count this as the end of pairing.
func usePairing(ctx context.Context, home string) bool { return askMac(ctx, home, pairProbe) }

// finishPairing tells the Mac that the pairing is final here, which makes it
// final there. It must come after provePairing and before sync, which may have
// reasons of its own not to call the Mac yet.
func finishPairing(ctx context.Context, home string) bool { return askMac(ctx, home, pairFinal) }

// askMac repeats one request without contents over the pairing, until the Mac
// answers or time runs out.
func askMac(ctx context.Context, home, path string) bool {
	p, err := loadPeer(home, readerName)
	if err != nil {
		return false
	}
	direct := slices.DeleteFunc(loadAddresses(home), func(at string) bool { return !localEndpoint(at) })
	for ctx.Err() == nil {
		if conn, _, err := p.race(ctx, direct); err == nil {
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			stop := context.AfterFunc(ctx, func() { conn.Close() })
			_, err = io.WriteString(conn, "HEAD "+path+" HTTP/1.1\r\nHost: "+macName+"\r\nConnection: close\r\n\r\n")
			reply := make([]byte, len("HTTP/1.1 204"))
			if err == nil {
				_, err = io.ReadFull(conn, reply)
			}
			stop()
			conn.Close()
			if err == nil && bytes.Equal(reply, []byte("HTTP/1.1 204")) {
				return true
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(300 * time.Millisecond):
		}
	}
	return false
}

func dialPair(ctx context.Context, at netip.Addr, port string) (net.Conn, error) {
	return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp4", net.JoinHostPort(at.String(), port))
}

// offerPairing lets this desk pair with a code and returns the pairing to use
// now, if any. It first removes one that was cut short, so sync does not start
// with half of it.
func (a *app) offerPairing(control, syncHome, listen string) string {
	home := syncHome
	switch {
	case readerTarget():
		home = readerHome
		a.dialing = newReaderPairing(a, home)
	case control != "":
		if home == "" {
			home = filepath.Join(filepath.Dir(control), "Sync")
		}
		a.pairing = newMacPairing(a, home, listen)
	default:
		return syncHome
	}
	if settlePairing(home) {
		return ""
	}
	return syncHome
}
