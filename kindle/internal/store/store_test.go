package store

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
)

var first = []byte(`{"tasks":["study","","",""],"history":{}}`)
var second = []byte(`{"tasks":["read","","",""],"history":{}}`)

func fresh(t *testing.T) (string, *Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "desk")
	s, err := Create(path, first)
	if err != nil {
		t.Fatal(err)
	}
	return path, s
}

func TestRestartAndConflicts(t *testing.T) {
	path, s := fresh(t)
	if _, err := Create(path, second); err == nil {
		t.Fatal("reinitialized")
	}
	v := s.View()
	v.Payload[0] = '!'
	if !bytes.Equal(s.View().Payload, first) {
		t.Fatal("aliased snapshot")
	}
	if err := s.Commit(1, second); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.Commit(1, first), ErrConflict) {
		t.Fatal("stale write")
	}
	next, err := Open(path)
	if err != nil || next.View().Generation != 2 || !bytes.Equal(next.View().Payload, second) {
		t.Fatal(err)
	}
	if err := next.Commit(2, first); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(s.Commit(2, second), ErrConflict) {
		t.Fatal("stale process")
	}
}

func TestInterruption(t *testing.T) {
	for _, point := range []string{"write", "sync", "close", "verify", "rename", "directory", "reply"} {
		t.Run(point, func(t *testing.T) {
			path, s := fresh(t)
			if err := s.Commit(1, second); err != nil {
				t.Fatal(err)
			}
			s.before = func(stage string) error {
				if stage == point {
					return syscall.ENOSPC
				}
				return nil
			}
			if err := s.Commit(2, first); err == nil {
				t.Fatal("acknowledged failure")
			}
			next, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if point == "directory" || point == "reply" {
				if next.View().Generation != 3 || !bytes.Equal(next.View().Payload, first) || !errors.Is(s.Commit(2, first), ErrRecovery) {
					t.Fatal("uncertain write not frozen")
				}
			} else if next.View().Generation != 2 || !bytes.Equal(next.View().Payload, second) {
				t.Fatal("lost acknowledged state")
			}
		})
	}
}

func TestCorruption(t *testing.T) {
	path, s := fresh(t)
	if err := s.Commit(1, second); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"state.B", "state.A"} {
		file := filepath.Join(path, name)
		if err := os.WriteFile(file, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		r, err := Open(path)
		if !errors.Is(err, ErrRecovery) {
			t.Fatal("silent recovery")
		}
		if name == "state.B" && (r == nil || !bytes.Equal(r.View().Payload, first) || !errors.Is(r.Commit(1, second), ErrRecovery)) {
			t.Fatal("bad recovery")
		}
		if data, _ := os.ReadFile(file); string(data) != "broken" {
			t.Fatal("damage overwritten")
		}
	}
}

func TestConcurrentWriters(t *testing.T) {
	path, s := fresh(t)
	other, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 20)
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(w *Store) { defer wg.Done(); results <- w.Commit(1, second) }([]*Store{s, other}[i%2])
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrConflict) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatal(successes)
	}
}

func TestInvalidAndUncertain(t *testing.T) {
	path, s := fresh(t)
	for _, invalid := range [][]byte{nil, []byte("null"), []byte("[]"), []byte(`{"outer":{"a":1,"\u0061":2}}`), bytes.Repeat([]byte("a"), maxBytes+1)} {
		if !errors.Is(s.Commit(1, invalid), ErrInvalid) {
			t.Fatal("accepted invalid document")
		}
	}
	if err := os.WriteFile(filepath.Join(path, ".pending-unused"), []byte("interrupted"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, "state.B")
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	other, _ := encode(Snapshot{1, second})
	for _, bad := range [][]byte{other, bytes.Replace(data, []byte("[2,"), []byte("[3,"), 1), bytes.Replace(data, []byte("study"), []byte("other"), 1)} {
		if err = os.WriteFile(file, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrRecovery) {
			t.Fatal("accepted ambiguous state")
		}
	}
	if err = os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrRecovery) {
		t.Fatal("recreated missing slot")
	}
	if err = os.Symlink(filepath.Join(path, "state.A"), file); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); !errors.Is(err, ErrRecovery) {
		t.Fatal("followed symlink")
	}
}

func TestCrash(t *testing.T) {
	if stage := os.Getenv("PIXEL_TEST_STAGE"); stage != "" {
		path := os.Getenv("PIXEL_TEST_FIXTURE")
		if filepath.Base(path) != "desk" || os.Getenv("PIXEL_TEST_CHILD") != "yes" {
			t.Fatal("missing fixture")
		}
		s, err := Create(path, first)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Commit(1, second); err != nil {
			t.Fatal(err)
		}
		s.before = func(point string) error {
			if point == stage {
				os.Exit(42)
			}
			return nil
		}
		t.Fatal(s.Commit(2, first))
	}
	for _, stage := range []string{"write", "sync", "close", "verify", "rename", "directory", "reply"} {
		t.Run(stage, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "desk")
			cmd := exec.Command(os.Args[0], "-test.run=^TestCrash$")
			cmd.Env = append(os.Environ(), "PIXEL_TEST_STAGE="+stage, "PIXEL_TEST_FIXTURE="+path, "PIXEL_TEST_CHILD=yes")
			var exit *exec.ExitError
			if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 42 {
				t.Fatal(err)
			}
			recovered, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			want := uint64(2)
			if stage == "directory" || stage == "reply" {
				want = 3
			}
			if recovered.View().Generation != want {
				t.Fatal("wrong generation")
			}
			if err := recovered.Commit(want, second); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestCreateStages(t *testing.T) {
	for _, point := range []string{"empty", "state.A", "state.B", "published"} {
		t.Run(point, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "desk")
			_, err := create(path, first, func(stage string) error {
				if stage == point {
					return syscall.ENOSPC
				}
				return nil
			})
			if err == nil {
				t.Fatal("acknowledged partial create")
			}
			if point == "published" {
				if !errors.Is(err, ErrRecovery) {
					t.Fatal("ambiguous publish")
				}
				s, e := Open(path)
				if e != nil || !bytes.Equal(s.View().Payload, first) {
					t.Fatal("missing published snapshot", e)
				}
				if _, e = Create(path, second); !errors.Is(e, os.ErrExist) {
					t.Fatal("replacement allowed")
				}
			} else {
				if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("partial directory was published")
				}
				if _, err := Create(path, second); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
func TestConcurrentCreate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "desk")
	results := make(chan error, 2)
	for _, data := range [][]byte{first, second} {
		go func(data []byte) { _, err := Create(path, data); results <- err }(data)
	}
	a, b := <-results, <-results
	if !(a == nil && errors.Is(b, os.ErrExist) || b == nil && errors.Is(a, os.ErrExist)) {
		t.Fatal(a, b)
	}
	if _, err := Open(path); err != nil {
		t.Fatal(err)
	}
}

func TestVerifyUncertainCommit(t *testing.T) {
	for _, stage := range []string{"directory", "reply"} {
		t.Run(stage, func(t *testing.T) {
			_, s := fresh(t)
			s.before = func(name string) error {
				if name == stage || name == "reconcile" {
					return syscall.EIO
				}
				return nil
			}
			if !errors.Is(s.Commit(1, second), ErrRecovery) {
				t.Fatal("expected frozen writer")
			}
			if ok, err := s.Reconcile(1, first); ok || !errors.Is(err, ErrConflict) {
				t.Fatal("accepted a different record")
			}
			if ok, err := s.Reconcile(1, second); ok || !errors.Is(err, syscall.EIO) {
				t.Fatal("accepted failed sync")
			}
			if s.View().Generation != 1 || !errors.Is(s.Commit(1, second), ErrRecovery) {
				t.Fatal("thawed early")
			}
			s.before = nil
			if ok, err := s.Reconcile(1, second); !ok || err != nil || s.View().Generation != 2 {
				t.Fatal(err)
			}
			if err := s.Commit(2, first); err != nil {
				t.Fatal(err)
			}
		})
	}
	path, s := fresh(t)
	s.frozen = true
	if ok, err := s.Reconcile(1, second); ok || err != nil {
		t.Fatal("previous state not confirmed")
	}
	if err := s.Commit(1, second); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "state.B"), []byte("bad"), 0600); err != nil {
		t.Fatal(err)
	}
	candidate, err := Open(path)
	if !errors.Is(err, ErrRecovery) {
		t.Fatal(err)
	}
	if ok, err := candidate.Reconcile(1, second); ok || !errors.Is(err, ErrRecovery) {
		t.Fatal("thawed damaged pair")
	}
}

// One slot is unreadable and the other is whole. Open still refuses, and
// Repair rebuilds the pair without losing the damaged file.
func TestRepairRebuildsFromTheWholeSlot(t *testing.T) {
	same := func(v Snapshot) ([]byte, error) { return v.Payload, nil }
	for _, c := range []struct {
		saves      int
		broken     string
		want       []byte
		generation uint64
	}{
		{0, "state.A", first, 1}, {0, "state.B", first, 2},
		{1, "state.A", second, 3}, // the older slot, as a cut during a save leaves it
		{1, "state.B", first, 2},  // the newer slot: its save did not last
		{2, "state.B", first, 4}, {2, "state.A", second, 3},
	} {
		path, s := fresh(t)
		for i, payload := range [][]byte{second, first}[:c.saves] {
			if err := s.Commit(uint64(i+1), payload); err != nil {
				t.Fatal(err)
			}
		}
		file := filepath.Join(path, c.broken)
		if err := os.WriteFile(file, []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(path); !errors.Is(err, ErrRecovery) {
			t.Fatal("Open repaired by itself")
		}
		r, err := Repair(path, same)
		if err != nil || r.View().Generation != c.generation || !bytes.Equal(r.View().Payload, c.want) {
			t.Fatal(c, err, r)
		}
		kept, _ := filepath.Glob(filepath.Join(path, "damaged-"+c.broken+"-*"))
		if data, _ := os.ReadFile(kept[0]); len(kept) != 1 || string(data) != "broken" {
			t.Fatal("the damaged file was not kept", kept)
		}
		if err = r.Commit(c.generation, second); err != nil {
			t.Fatal("no save after the repair:", err)
		}
		again, err := Open(path)
		if err != nil || again.View().Generation != c.generation+1 || !bytes.Equal(again.View().Payload, second) {
			t.Fatal("not whole after the repair:", err)
		}
		// Nothing to repair when both are whole.
		if _, err = Repair(path, same); !errors.Is(err, ErrRecovery) {
			t.Fatal("repaired a whole pair")
		}
	}
	// Neither slot is whole: nothing is touched.
	path, _ := fresh(t)
	for _, name := range []string{"state.A", "state.B"} {
		if err := os.WriteFile(filepath.Join(path, name), []byte("broken"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Repair(path, same); !errors.Is(err, ErrRecovery) {
		t.Fatal("repaired from nothing")
	}
	if kept, _ := filepath.Glob(filepath.Join(path, "damaged-*")); len(kept) != 0 {
		t.Fatal("moved files with nothing to repair from")
	}
}

// A slot that could not be read this once may be whole. Repair leaves it.
func TestRepairLeavesAnUnreadableSlot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	path, s := fresh(t)
	if err := s.Commit(1, second); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(path, "state.B")
	if err := os.Chmod(file, 0); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(file, 0600)
	if _, err := Repair(path, func(v Snapshot) ([]byte, error) { return v.Payload, nil }); !errors.Is(err, ErrRecovery) {
		t.Fatal("rebuilt over a slot that was only unreadable:", err)
	}
	if kept, _ := filepath.Glob(filepath.Join(path, "damaged-*")); len(kept) != 0 {
		t.Fatal("the newest slot was moved aside")
	}
	os.Chmod(file, 0600)
	if again, err := Open(path); err != nil || !bytes.Equal(again.View().Payload, second) {
		t.Fatal("the newest save was lost:", err)
	}
}
