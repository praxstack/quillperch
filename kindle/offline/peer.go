package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"io"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

const macName = "mac.pixel-companion.invalid"
const readerName = "reader.pixel-companion.invalid"

var errPeer = errors.New("peer identity unavailable or unverified")

// The physical reader keeps its key in one place only: a root-owned folder on
// the internal ext3 volume. The USB volume has no permissions and is copied by
// any computer it is plugged into.
const readerHome = "/var/local/pixel-companion"
const extVolume = 0xEF53 // ext2, ext3 and ext4 share this number

func readerKeyPlace(dir string, volume func(string) int64) bool {
	return dir == readerHome && os.Geteuid() == 0 && volume(filepath.Dir(dir)) == extVolume
}
func volumeType(dir string) int64 {
	var info syscall.Statfs_t
	if syscall.Statfs(dir, &info) != nil {
		return 0
	}
	return int64(info.Type)
}
func keyPlace(dir string) bool {
	return filepath.IsAbs(dir) && dir == filepath.Clean(dir) && (!readerTarget() || readerKeyPlace(dir, volumeType))
}
func privateHome(dir string) bool {
	if !keyPlace(dir) || (readerTarget() && volumeType(dir) != extVolume) {
		return false
	}
	if reclaims {
		reclaimHome(dir)
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || resolved != dir || strings.HasPrefix(dir+"/", "/mnt/us/") {
		return false
	}
	info, err := os.Lstat(dir)
	return err == nil && info.IsDir() && info.Mode().Perm() == 0700 &&
		info.Sys().(*syscall.Stat_t).Uid == uint32(os.Geteuid())
}

// Each time the Kindle's own software starts it hands everything in /var/local
// to the group javausers with the owner's rights (framework.conf: chgrp -R,
// chmod -R g=u, g+s on folders). Measured on firmware 5.18.1.1.1: after a
// restart the pairing folder is 2770 and its files 660, and the checks here
// then refused the pairing until the owner paired again. Take back a folder
// that is still root's own, and only the plain files root owns inside it.
//
// What this gives up: from each restart until the desk is next opened, that
// group, which is the Kindle's own reading software, can read the key, write
// over the trusted certificate in place, or remove the mark of an ended
// pairing. Root still owning a file no longer proves root wrote it. Before
// this, every restart ended the pairing instead. Closing the gap needs a
// place the start-up does not loosen, or a change to how the Kindle starts,
// which this desk never makes. SECURITY.md says the same.
var reclaims = readerTarget()

func reclaimHome(dir string) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode().Perm() == 0700 && info.Mode()&os.ModeSetgid == 0 {
		return
	}
	// Everything below acts on what was opened and looked at, never on
	// whatever a path names a moment later. The folder is still writable by
	// the group while this runs.
	const open = os.O_RDONLY | syscall.O_NOFOLLOW | syscall.O_NONBLOCK
	folder, err := os.OpenFile(dir, open|syscall.O_DIRECTORY, 0)
	if err != nil {
		return
	}
	defer folder.Close()
	owner, group := uint32(os.Geteuid()), os.Getegid()
	if info, err = folder.Stat(); err != nil || !info.IsDir() || info.Sys().(*syscall.Stat_t).Uid != owner {
		return
	}
	names, err := folder.Readdirnames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		// By path: if the folder's name is pointed elsewhere mid-way, a file of
		// root's with the same name there could be tightened. Never loosened.
		f, err := os.OpenFile(filepath.Join(dir, name), open, 0)
		if errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENXIO) {
			continue // A link, a socket, or a file that has gone, is left alone.
		}
		if err != nil {
			return // Try again at the next look. The folder stays marked as loose.
		}
		info, err := f.Stat()
		mine := err == nil && info.Mode().IsRegular() && info.Sys().(*syscall.Stat_t).Uid == owner
		done := !mine || f.Chown(-1, group) == nil && f.Chmod(0600) == nil
		f.Close()
		if !done {
			return
		}
	}
	// The folder goes last. Its mode is what says the work is done, so a
	// power cut half way is finished the next time.
	if folder.Chown(-1, group) == nil {
		_ = folder.Chmod(0700)
	}
}

func smallFile(path string, private bool) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errPeer
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 8192 ||
		(private && (info.Mode().Perm() != 0600 || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()))) {
		return nil, errPeer
	}
	data, err := io.ReadAll(io.LimitReader(f, 8193))
	if err != nil || len(data) > 8192 {
		return nil, errPeer
	}
	return data, nil
}
func exclusive(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return errPeer
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return errPeer
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return errPeer
	}
	return errors.Join(dir.Sync(), dir.Close())
}

func createIdentity(dir, role string) (string, error) {
	if !keyPlace(dir) || (role != macName && role != readerName) || (readerTarget() && role != readerName) {
		return "", errPeer
	}
	if emptyHome(dir) != nil {
		return "", errPeer
	}
	id, err := newIdentity(role)
	if err != nil || id.save(dir) != nil {
		return "", errPeer
	}
	return id.fingerprint, nil
}

// emptyHome makes the private folder, or accepts one without an identity. A
// folder made in a place that cannot hold a key goes away again.
func emptyHome(dir string) error {
	err := os.Mkdir(dir, 0700)
	if err == nil && !privateHome(dir) {
		_ = os.Remove(dir)
		return errPeer
	}
	if err != nil && !onlyCopies(dir) {
		return errPeer
	}
	return nil
}

// holdsKeys reports whether a pairing could be kept here, and leaves no trace.
func holdsKeys(dir string) bool {
	err := os.Mkdir(dir, 0700)
	private := privateHome(dir)
	if err == nil {
		_ = os.Remove(dir)
	}
	return private
}

// identity is a new key and its certificate that no disk has seen yet.
type identity struct {
	key, public []byte
	fingerprint string
}

func (id identity) save(dir string) error {
	if exclusive(filepath.Join(dir, "identity.key"), id.key) != nil || exclusive(filepath.Join(dir, "public.pem"), id.public) != nil {
		return errPeer
	}
	return nil
}

func newIdentity(role string) (identity, error) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return identity{}, errPeer
	}
	usage := x509.ExtKeyUsageClientAuth
	if role == macName {
		usage = x509.ExtKeyUsageServerAuth
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: role}, DNSNames: []string{role},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{usage}, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, pub, key)
	if err != nil {
		return identity{}, errPeer
	}
	secretDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return identity{}, errPeer
	}
	return identity{pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: secretDER}),
		pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), fingerprint(der)}, nil
}

func certificate(data []byte, role string) (*x509.Certificate, error) {
	return certificateAt(data, role, time.Now())
}

// certificateAt checks a certificate as of a moment. A stored one was checked
// when it was enrolled, so the zero time leaves its dates to usable. A device
// with a wrong clock must get far enough to hear that its clock is wrong.
func certificateAt(data []byte, role string, at time.Time) (*x509.Certificate, error) {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(rest) != 0 || !bytes.Equal(pem.EncodeToMemory(block), data) {
		return nil, errPeer
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil || c.IsCA || len(c.DNSNames) != 1 || c.DNSNames[0] != role || len(c.ExtKeyUsage) != 1 {
		return nil, errPeer
	}
	usage := x509.ExtKeyUsageClientAuth
	if role == macName {
		usage = x509.ExtKeyUsageServerAuth
	}
	if c.ExtKeyUsage[0] != usage || c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) != nil {
		return nil, errPeer
	}
	if at.IsZero() {
		at = c.NotBefore
	}
	roots := x509.NewCertPool()
	roots.AddCert(c)
	if _, err = c.Verify(x509.VerifyOptions{CurrentTime: at, Roots: roots, DNSName: role, KeyUsages: []x509.ExtKeyUsage{usage}}); err != nil {
		return nil, errPeer
	}
	return c, nil
}
func localIdentity(dir, role string) (tls.Certificate, error) {
	if !privateHome(dir) {
		return tls.Certificate{}, errPeer
	}
	cert, e := smallFile(filepath.Join(dir, "public.pem"), true)
	if e != nil {
		return tls.Certificate{}, errPeer
	}
	if _, e = certificateAt(cert, role, time.Time{}); e != nil {
		return tls.Certificate{}, errPeer
	}
	key, e := smallFile(filepath.Join(dir, "identity.key"), true)
	if e != nil {
		return tls.Certificate{}, errPeer
	}
	return tls.X509KeyPair(cert, key)
}
func opposite(role string) string {
	if role == macName {
		return readerName
	}
	return macName
}
func enroll(dir, role, file, expected string) error {
	data, err := smallFile(file, false)
	if err != nil {
		return errPeer
	}
	return enrollCard(dir, role, data, expected)
}
func enrollCard(dir, role string, data []byte, expected string) error {
	if _, err := localIdentity(dir, role); err != nil {
		return errPeer
	}
	c, err := certificate(data, opposite(role))
	if err != nil || expected != fingerprint(c.Raw) {
		return errPeer
	}
	if role == readerName && markFirstPair() != nil {
		return errPeer
	}
	return exclusive(filepath.Join(dir, "peer.pem"), data)
}

type peer struct {
	home    string
	pinned  []byte
	config  *tls.Config
	expires time.Time    // when the first of the two certificates ends
	asked   atomic.Int64 // when the whole network was last asked for the Mac
}

// usable also fails once a certificate has run out. Then only pairing again
// helps, which "away" would not tell.
func (p *peer) usable() bool { return time.Now().Before(p.expires) && p.active() }

func (p *peer) active() bool {
	if !privateHome(p.home) {
		return false
	}
	if _, err := os.Lstat(filepath.Join(p.home, "revoked")); !os.IsNotExist(err) {
		return false
	}
	if _, err := smallFile(filepath.Join(p.home, "identity.key"), true); err != nil {
		return false
	}
	current, e := smallFile(filepath.Join(p.home, "peer.pem"), true)
	return e == nil && bytes.Equal(current, p.pinned)
}

func loadPeer(dir, role string) (*peer, error) {
	local, err := localIdentity(dir, role)
	if err != nil {
		return nil, errPeer
	}
	data, err := smallFile(filepath.Join(dir, "peer.pem"), true)
	if err != nil {
		return nil, errPeer
	}
	remote, err := certificateAt(data, opposite(role), time.Time{})
	if err != nil {
		return nil, errPeer
	}
	pool := x509.NewCertPool()
	pool.AddCert(remote)
	p := &peer{home: dir, pinned: data, expires: remote.NotAfter}
	if own, err := x509.ParseCertificate(local.Certificate[0]); err != nil {
		return nil, errPeer
	} else if own.NotAfter.Before(p.expires) {
		p.expires = own.NotAfter
	}
	if !p.active() {
		return nil, errPeer
	}
	cfg := &tls.Config{Certificates: []tls.Certificate{local}, MinVersion: tls.VersionTLS13, SessionTicketsDisabled: true}
	if role == macName {
		cfg.ClientCAs = pool
		cfg.ClientAuth = tls.RequireAndVerifyClientCert
	} else {
		cfg.RootCAs = pool
		cfg.ServerName = macName
	}
	// Standard chain, name and role verification remains enabled. Additionally
	// bind the connection to the exact certificate approved at enrollment.
	// usable checks its end. Its start is before the day of pairing, so only a
	// wrong clock can be earlier, and the first exchange says that in words.
	cfg.Time = func() time.Time { return remote.NotBefore }
	cfg.VerifyConnection = func(s tls.ConnectionState) error {
		if !p.usable() || len(s.VerifiedChains) == 0 || len(s.PeerCertificates) != 1 || !bytes.Equal(remote.Raw, s.PeerCertificates[0].Raw) {
			return errPeer
		}
		return nil
	}
	p.config = cfg
	return p, nil
}

// Export only the certificate already matched to the local private key.
// Previewed peer files must be canonical certificates for the opposite role.
func publicCard(dir, role, incoming string) ([]byte, error) {
	local, err := localIdentity(dir, role)
	if err != nil || len(local.Certificate) != 1 {
		return nil, errPeer
	}
	if _, err = os.Lstat(filepath.Join(dir, "revoked")); !os.IsNotExist(err) {
		return nil, errPeer
	}
	if incoming == "" {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: local.Certificate[0]}), nil
	}
	data, err := smallFile(incoming, false)
	if err != nil {
		return nil, errPeer
	}
	if _, err = certificate(data, opposite(role)); err != nil {
		return nil, errPeer
	}
	return data, nil
}
