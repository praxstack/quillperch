package main

import (
	"errors"
	"image/png"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A crashed app leaves its socket file behind. Nobody listens on it, so the
// Mac desk is closed and pairing can go on.
func TestADeadSocketDoesNotStopPairing(t *testing.T) {
	f := fakeKindle(t)
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	if _, err = os.Lstat(f.socket); err != nil {
		t.Fatal("the test left no dead socket")
	}
	if err = (&tool{client: newClient(f.socket)}).closeMac(); err != nil {
		t.Fatal(err)
	}
	// A busy app can refuse a connection too. It still holds its lock.
	lock, err := os.Create(filepath.Join(f.dir, "control.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if err = (&tool{client: newClient(f.socket)}).closeMac(); err == nil {
		t.Fatal("took a running app for a closed one")
	}
}

// At the time limit the script is interrupted, not killed, so that it can
// remove what it made. It is told which Mac helper to use.
func TestASlowPairingCanCleanUp(t *testing.T) {
	f := fakeKindle(t)
	f.ok("kindle", "connect", "root@reader")
	helper := filepath.Join(f.dir, "Applications/Quillperch.app/Contents/MacOS/desk-server")
	os.MkdirAll(filepath.Dir(helper), 0700)
	os.WriteFile(helper, []byte("x"), 0700)
	script, limit := pairScript, pairLimit
	t.Cleanup(func() { pairScript, pairLimit = script, limit })
	pairLimit = 2 * time.Second
	pairScript = `
import os, sys, time
try:
    time.sleep(20)
finally:
    with open(os.path.join(os.environ["HOME"], "cleaned"), "w") as f:
        f.write(sys.argv[sys.argv.index("--helper") + 1])
`
	x := &tool{client: newClient(f.socket), out: &strings.Builder{}, launch: func() error { return errors.New("not in this test") }}
	if _, err := x.pair(kindle{Host: "root@reader"}, "pair"); err == nil {
		t.Fatal("a pairing that ran out of time was reported as done")
	}
	if got, _ := os.ReadFile(filepath.Join(f.dir, "cleaned")); string(got) != helper {
		t.Fatalf("cleaned up with %q", got)
	}
}

// Without Python nothing may be closed first, and the message names the way
// that needs none.
func TestPairingOverSSHLooksForPythonFirst(t *testing.T) {
	f := fakeKindle(t)
	f.ok("kindle", "connect", "root@reader")
	original := pairScript
	t.Cleanup(func() { pairScript = original })
	pairScript = "print()"
	t.Setenv("PATH", f.dir)
	got := f.fails(exitRefused, "kindle", "pair")["error"].(map[string]any)
	if !strings.Contains(got["message"].(string), "Python 3") || !strings.Contains(got["hint"].(string), "pixel pair --code") {
		t.Fatal(got)
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "log")); len(data) != 0 {
		t.Fatalf("the desk was touched first: %s", data)
	}
}

// An odd reply is an error. It must not end the command or the MCP server.
func TestOddRepliesAreErrors(t *testing.T) {
	for _, body := range []string{
		`{"linked":true}`, `{"linked":true,"folder":1,"daily":null,"inbox":[]}`,
		`{"linked":true,"folder":"a","daily":"b","inbox":"c","pins":[7,null]}`,
		`{"connectors":[1,null,"x"]}`, `{"connector":{"choices":[1],"items":[null]}}`, `{"id":"ab"}`, `{}`, `[]`, `null`,
	} {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/state" {
				w.Write(encode(map[string]any{"revision": "5", "state": seed(nil), "offset": 0}))
				return
			}
			w.Write([]byte(body))
		}))
		dir, err := os.MkdirTemp("", "px")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		ln, err := net.Listen("unix", filepath.Join(dir, "s"))
		if err != nil {
			t.Fatal(err)
		}
		server.Listener.Close()
		server.Listener = ln
		server.Start()
		picture := filepath.Join(dir, "a.png")
		file, err := os.Create(picture)
		if err != nil {
			t.Fatal(err)
		}
		png.Encode(file, photo(300, 400))
		file.Close()
		for _, args := range [][]string{{"notes", "status"}, {"connect", "list"}, {"connect", "show", "notes"}, {"wallpaper", "add", picture}} {
			func() {
				defer func() {
					if p := recover(); p != nil {
						t.Errorf("%v with %s ended the tool: %v", args, body, p)
					}
				}()
				x := &tool{now: time.Now, in: strings.NewReader(""), out: &strings.Builder{}, launch: func() error { return nil }}
				x.main(append([]string{"--socket", filepath.Join(dir, "s")}, args...), &strings.Builder{})
			}()
		}
		server.Close()
	}
}

// pixel calendar list prints the Mac's own identifiers. The desk's copy holds
// a hash of each, so hiding by a listed one has to compare the hash.
func TestHideByListedID(t *testing.T) {
	// The same value as Agenda.key("abc") in mac/Agenda.swift.
	if got := agendaKey("abc"); got != "ba7816bf8f01cfea414140de5dae2223" {
		t.Fatal(got)
	}
	f := open(t, nil)
	feed := encode(map[string]any{"asof": time.Now().Unix(), "events": []any{},
		"calendars": []any{map[string]string{"id": agendaKey("abc"), "name": "Study", "account": "iCloud"}}})
	if _, _, err := newClient(f.socket).send("PUT", "/agenda", feed, 5*time.Second); err != nil {
		t.Fatal(err)
	}
	f.ok("calendar", "hide", "abc")
	if got := f.ok("show")["hidden"]; got != 1.0 {
		t.Fatal(got)
	}
}
