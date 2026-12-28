// Package store owns the reader's two local generations. Callers validate
// domain fields before committing and before using a recovered projection.
package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"
)

const maxBytes = 8 << 20

var (
	ErrRecovery = errors.New("storage uncertain: preserve both files and inspect")
	ErrConflict = errors.New("saved generation changed: reopen before retrying")
	ErrInvalid  = errors.New("invalid snapshot")
)

type Snapshot struct {
	Generation uint64
	Payload    json.RawMessage
}
type Store struct {
	mu      sync.Mutex
	dir     string
	current Snapshot
	frozen  bool
	before  func(string) error
}
type envelope struct {
	Record json.RawMessage `json:"record"`
	SHA256 string          `json:"sha256"`
}

func (s *Store) View() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return Snapshot{s.current.Generation, bytes.Clone(s.current.Payload)}
}

// Reject ambiguous keys, including escaped spellings of an existing key.
func checkValue(d *json.Decoder, depth int) error {
	if depth > 64 {
		return ErrInvalid
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	seen := map[string]bool{}
	for d.More() {
		if delim == '{' {
			k, e := d.Token()
			if e != nil {
				return e
			}
			key, ok := k.(string)
			if !ok || seen[key] {
				return ErrInvalid
			}
			seen[key] = true
		}
		if err := checkValue(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

// ValidDocument checks byte limits, UTF-8, nesting and duplicate object keys.
func ValidDocument(data []byte) bool {
	if len(data) == 0 || len(data) > maxBytes || !utf8.Valid(data) || !json.Valid(data) || bytes.TrimSpace(data)[0] != '{' {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	return checkValue(d, 0) == nil
}

func encode(v Snapshot) ([]byte, error) {
	if v.Generation == 0 || !ValidDocument(v.Payload) {
		return nil, ErrInvalid
	}
	raw, err := json.Marshal([]any{2, strconv.FormatUint(v.Generation, 10), v.Payload})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(raw)
	data, err := json.Marshal(envelope{raw, hex.EncodeToString(sum[:])})
	if len(data) > maxBytes {
		return nil, ErrInvalid
	}
	return data, err
}

func read(file string) (Snapshot, error) {
	var v Snapshot
	info, err := os.Lstat(file)
	if err != nil {
		return v, err
	}
	if !info.Mode().IsRegular() || info.Size() > maxBytes {
		return v, ErrInvalid
	}
	f, err := os.Open(file)
	if err != nil {
		return v, err
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	err = errors.Join(err, f.Close())
	if err != nil {
		return v, err
	}
	var e envelope
	var parts []json.RawMessage
	if !ValidDocument(data) || json.Unmarshal(data, &e) != nil || json.Unmarshal(e.Record, &parts) != nil || len(parts) != 3 || string(parts[0]) != "2" {
		return v, ErrInvalid
	}
	var g string
	if json.Unmarshal(parts[1], &g) != nil {
		return v, ErrInvalid
	}
	n, err := strconv.ParseUint(g, 10, 64)
	if err != nil {
		return v, ErrInvalid
	}
	v = Snapshot{n, parts[2]}
	// The on-disk envelope is canonical. Re-encoding also checks the checksum,
	// field names, numeric spelling and any unknown fields.
	encoded, err := encode(v)
	if err != nil || !bytes.Equal(data, encoded) {
		return Snapshot{}, ErrInvalid
	}
	return v, nil
}

func scan(dir string) (Snapshot, error) {
	a, ea := read(filepath.Join(dir, "state.A"))
	b, eb := read(filepath.Join(dir, "state.B"))
	if ea != nil || eb != nil {
		if ea == nil {
			return a, ErrRecovery
		}
		if eb == nil {
			return b, ErrRecovery
		}
		return Snapshot{}, ErrRecovery
	}
	if a.Generation == 1 && b.Generation == 1 && bytes.Equal(a.Payload, b.Payload) {
		return a, nil
	}
	if a.Generation%2 != 1 || b.Generation%2 != 0 {
		return Snapshot{}, ErrRecovery
	}
	if b.Generation > a.Generation {
		a, b = b, a
	}
	if a.Generation-b.Generation != 1 {
		return Snapshot{}, ErrRecovery
	}
	return a, nil
}

func locked(dir string, fn func(*os.File) error) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return ErrInvalid
	}
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	unlock, err := lockFolder(f)
	if err == nil {
		err = errors.Join(fn(f), unlock())
	}
	return errors.Join(err, f.Close())
}

// Create requires an absent destination. Build the full pair beside it
// before publication so a crash cannot expose an incomplete first save.
func Create(dir string, initial []byte) (*Store, error) {
	return create(dir, initial, nil)
}

func create(dir string, initial []byte, hook func(string) error) (*Store, error) {
	raw, err := encode(Snapshot{1, initial})
	if err != nil {
		return nil, err
	}
	dir = filepath.Clean(dir)
	parent := filepath.Dir(dir)
	err = locked(parent, func(d *os.File) error {
		if _, err := os.Lstat(dir); err == nil {
			return os.ErrExist
		} else if !os.IsNotExist(err) {
			return err
		}
		temp, err := os.MkdirTemp(parent, ".desk-create-")
		if err != nil {
			return err
		}
		s := &Store{dir: temp, before: hook}
		// An interrupted staging directory is never considered an active desk.
		// Preserve it for manual inspection, never adopt or erase it on retry.
		if err = s.stage("empty"); err != nil {
			return err
		}
		err = locked(temp, func(staging *os.File) error {
			for _, slot := range []string{"state.A", "state.B"} {
				if err := s.install(staging, slot, raw); err != nil {
					return err
				}
				if err := s.stage(slot); err != nil {
					return err
				}
			}
			_, err := scan(temp)
			return err
		})
		if err != nil {
			return err
		}
		if err = os.Rename(temp, dir); err != nil {
			return errors.Join(ErrRecovery, err)
		}
		if err = s.stage("published"); err == nil {
			err = syncFolder(d)
		}
		if err != nil {
			return errors.Join(ErrRecovery, err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return Open(dir)
}

// Open may return a read-only, older snapshot alongside ErrRecovery.
// No candidate is safe to activate automatically on any error.
func Open(dir string) (*Store, error) {
	dir = filepath.Clean(dir)
	// Reconcile a previous create whose directory rename had an uncertain sync.
	parent, err := os.Open(filepath.Dir(dir))
	if err != nil {
		return nil, err
	}
	if err = errors.Join(syncFolder(parent), parent.Close()); err != nil {
		return nil, errors.Join(ErrRecovery, err)
	}
	s := &Store{dir: dir}
	err = locked(dir, func(d *os.File) error {
		var err error
		s.current, err = scan(dir)
		if err == nil {
			err = syncFolder(d)
		}
		return err
	})
	if err != nil {
		if s.current.Generation == 0 {
			return nil, err
		}
		s.frozen = true
		return s, errors.Join(ErrRecovery, err)
	}
	return s, nil
}

// Repair rebuilds the pair when exactly one slot validates, which Open
// refuses to do by itself. A save only ever replaces the older slot, so a cut
// during one leaves the newest whole, and the survivor lacks at most the one
// save that did not last. The damaged file stays in the folder under another
// name. The survivor is saved again as the next generation, with the payload
// next returns for it.
func Repair(dir string, next func(Snapshot) ([]byte, error)) (*Store, error) {
	dir = filepath.Clean(dir)
	s := &Store{dir: dir}
	err := locked(dir, func(d *os.File) error {
		a, ea := read(filepath.Join(dir, "state.A"))
		b, eb := read(filepath.Join(dir, "state.B"))
		if (ea == nil) == (eb == nil) {
			return ErrRecovery
		}
		// A slot that could not be read this once may be whole. Only one that
		// was read and found wrong, or is not there, is rebuilt.
		if bad := errors.Join(ea, eb); !errors.Is(bad, ErrInvalid) && !errors.Is(bad, os.ErrNotExist) {
			return errors.Join(ErrRecovery, bad)
		}
		v, slot := a, "state.B"
		if ea != nil {
			v, slot = b, "state.A"
		}
		replacement := Snapshot{v.Generation + 1, v.Payload}
		if v.Generation == 1 && slot == "state.A" {
			replacement.Generation = 1 // the pair a new desk starts with
		} else if (slot == "state.B") != (v.Generation%2 == 1) || v.Generation == math.MaxUint64 {
			return ErrRecovery
		} else if replacement.Payload, ea = next(v); ea != nil {
			return errors.Join(ErrRecovery, ea)
		}
		raw, err := encode(replacement)
		if err != nil {
			return errors.Join(ErrRecovery, err)
		}
		file := filepath.Join(dir, slot)
		if _, err = os.Lstat(file); err == nil {
			err = os.Rename(file, filepath.Join(dir, "damaged-"+slot+"-"+strconv.FormatInt(time.Now().UnixNano(), 10)))
		} else if os.IsNotExist(err) {
			err = nil
		}
		if err != nil {
			return errors.Join(ErrRecovery, err)
		}
		s.current = v
		if err = s.install(d, slot, raw); err != nil {
			return errors.Join(ErrRecovery, err)
		}
		_, err = scan(dir)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Store) stage(name string) error {
	if s.before != nil {
		return s.before(name)
	}
	return nil
}
func (s *Store) install(dir *os.File, slot string, raw []byte) error {
	f, err := os.CreateTemp(s.dir, ".pending-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err = s.stage("write"); err == nil {
		_, err = f.Write(raw)
	}
	if err == nil {
		err = s.stage("sync")
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, s.stage("close"), f.Close())
	if err != nil {
		return err
	}
	if err = s.stage("verify"); err != nil {
		return err
	}
	v, err := read(tmp)
	if err != nil {
		return err
	}
	check, err := encode(v)
	if err != nil || !bytes.Equal(check, raw) {
		return ErrInvalid
	}
	if err = s.stage("rename"); err != nil {
		return err
	}
	s.frozen = true
	if err = os.Rename(tmp, filepath.Join(s.dir, slot)); err != nil {
		return errors.Join(ErrRecovery, err)
	}
	if err = s.stage("directory"); err == nil {
		err = syncFolder(dir)
	}
	if err == nil {
		err = s.stage("reply")
	}
	if err != nil {
		return errors.Join(ErrRecovery, err)
	}
	s.current = v
	s.frozen = false
	return nil
}

func (s *Store) Commit(base uint64, payload []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.frozen {
		return ErrRecovery
	}
	if base != s.current.Generation {
		return ErrConflict
	}
	if base == math.MaxUint64 {
		return ErrInvalid
	}
	raw, err := encode(Snapshot{base + 1, payload})
	if err != nil {
		return err
	}
	err = locked(s.dir, func(d *os.File) error {
		current, err := scan(s.dir)
		if err != nil {
			return err
		}
		if current.Generation != base || !bytes.Equal(current.Payload, s.current.Payload) {
			return ErrConflict
		}
		slot := "state.A"
		if base%2 == 1 {
			slot = "state.B"
		}
		return s.install(d, slot, raw)
	})
	if errors.Is(err, ErrRecovery) || err != nil && s.current.Generation != base {
		s.frozen = true
		return errors.Join(ErrRecovery, err)
	}
	return err
}

// Reconcile checks a failed commit without issuing another write. A successful
// rescan may prove either that this exact update landed or that the previous
// state is still current. Never thaw on a single surviving slot or a conflict.
func (s *Store) Reconcile(base uint64, proposed []byte) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.frozen || base == math.MaxUint64 || base == 0 {
		return false, ErrConflict
	}
	encoded, err := encode(Snapshot{base + 1, proposed})
	if err != nil {
		return false, err
	}
	var verified Snapshot
	err = locked(s.dir, func(d *os.File) error {
		disk, e := scan(s.dir)
		if e != nil {
			return e
		}
		switch disk.Generation {
		case base:
			if s.current.Generation != base || !bytes.Equal(disk.Payload, s.current.Payload) {
				return ErrConflict
			}
		case base + 1:
			actual, e := encode(disk)
			if e != nil || !bytes.Equal(actual, encoded) {
				return ErrConflict
			}
		default:
			return ErrConflict
		}
		if e = s.stage("reconcile"); e != nil {
			return e
		}
		if e = syncFolder(d); e != nil {
			return e
		}
		verified = disk
		return nil
	})
	if err != nil {
		return false, err
	}
	s.current = verified
	s.frozen = false
	return verified.Generation == base+1, nil
}
