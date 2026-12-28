package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pretend answers on a socket like the app would, but with chosen replies to
// edits. It counts them, to show that nothing is sent twice by accident.
func pretend(t *testing.T, replies func(edit int, w http.ResponseWriter)) (*fixture, *atomic.Int32) {
	dir, err := os.MkdirTemp("", "px")
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, dir: dir, socket: filepath.Join(dir, "s")}
	ln, err := net.Listen("unix", f.socket)
	if err != nil {
		t.Fatal(err)
	}
	edits := new(atomic.Int32)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"revision": "5", "state": seed(nil), "offset": 0})
	})
	mux.HandleFunc("GET /changes", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "not json") })
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) })
	mux.HandleFunc("POST /ops", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("base") != "5" {
			t.Error("edit sent without its base", r.URL)
		}
		replies(int(edits.Add(1)), w)
	})
	server := &http.Server{Handler: mux}
	go server.Serve(ln)
	t.Cleanup(func() { server.Close(); os.RemoveAll(dir) })
	return f, edits
}

func TestRepliesBecomeExitCodes(t *testing.T) {
	code := func(status int, body string) func(int, http.ResponseWriter) {
		return func(_ int, w http.ResponseWriter) { w.WriteHeader(status); io.WriteString(w, body) }
	}
	for _, c := range []struct {
		name  string
		reply func(int, http.ResponseWriter)
		exit  int
		says  string
		edits int
	}{
		{"recovery", code(503, `{"error":"recovery"}`), exitUnsaved, "needs_attention", 1},
		{"busy", code(503, `{"error":"busy"}`), exitUnsaved, "busy", 1},
		{"disk", code(503, `{"error":"unsaved"}`), exitUnsaved, "unsaved", 1},
		{"large", code(413, ""), exitUsage, "too large", 1},
		{"unknown", code(418, ""), exitInternal, "418", 1},
		{"garbage", code(200, "{"), exitInternal, "cannot read", 1},
		{"picture", code(422, `{"error":"picture"}`), exitRefused, here("picture is not on this Mac"), 1},
		{"unfit", code(422, `{"error":"invalid"}`), exitRefused, "did not accept", 2},
		{"lost reply", func(int, http.ResponseWriter) { panic(http.ErrAbortHandler) }, exitUnsaved, "unconfirmed", 1},
		{"cut reply", func(_ int, w http.ResponseWriter) {
			w.Header().Set("Content-Length", "50")
			io.WriteString(w, "{")
		}, exitUnsaved, "unconfirmed", 1},
		{"moved twice", func(n int, w http.ResponseWriter) {
			if n < 3 {
				w.WriteHeader(409)
				return
			}
			io.WriteString(w, `{"revision":"6"}`)
		}, 0, "owl", 3},
		{"midnight", func(n int, w http.ResponseWriter) {
			if n == 1 {
				w.WriteHeader(422)
				return
			}
			io.WriteString(w, `{"revision":6}`)
		}, 0, "owl", 2},
	} {
		f, edits := pretend(t, c.reply)
		got, r := f.try("", "pet", "owl")
		if got != c.exit || !strings.Contains(fmt.Sprint(r), c.says) || int(edits.Load()) != c.edits {
			t.Error(c.name, got, r, edits.Load())
		}
	}
	f, _ := pretend(t, code(422, ""))
	f.fails(exitClock, "timer", "start")
	f.fails(exitInternal, "watch")
	f.fails(exitInternal, "status")
	// The wait has an end even if someone else saves all the time.
	old := patience
	patience = 200 * time.Millisecond
	defer func() { patience = old }()
	f, edits := pretend(t, code(409, ""))
	if r := f.fails(exitRefused, "pet", "owl"); !strings.Contains(fmt.Sprint(r), "kept changing") || edits.Load() < 2 {
		t.Fatal(r, edits.Load())
	}
}

func TestDefaultSocket(t *testing.T) {
	t.Setenv("PIXEL_SOCKET", "/x/y.sock")
	if defaultSocket() != "/x/y.sock" {
		t.Fatal("override")
	}
	t.Setenv("PIXEL_SOCKET", "")
	t.Setenv("HOME", "/Users/test")
	t.Setenv("QUILLPERCH_DATA", "")
	t.Setenv("XDG_DATA_HOME", "")
	want := "/Users/test/Library/Application Support/Pixel Companion Pilot/control.sock"
	if !mac {
		want = "/Users/test/.local/share/quillperch/control.sock"
	}
	if defaultSocket() != want {
		t.Fatal(defaultSocket())
	}
	if t.Setenv("XDG_DATA_HOME", "/data"); !mac && defaultSocket() != "/data/quillperch/control.sock" {
		t.Fatal(defaultSocket())
	}
	if t.Setenv("QUILLPERCH_DATA", "/desk"); !mac && defaultSocket() != "/desk/control.sock" {
		t.Fatal(defaultSocket())
	}
}

func TestWatchStreamsUntilTheAppQuits(t *testing.T) {
	for _, asJSON := range []bool{true, false} {
		f := open(t, nil)
		read, write := io.Pipe()
		done := make(chan int)
		go func() {
			var bad bytes.Buffer
			args := []string{"--socket", f.socket, "watch"}
			if asJSON {
				args = append(args, "--json")
			}
			x := &tool{now: time.Now, out: write}
			code := x.main(args, &bad)
			write.Close()
			done <- code
		}()
		rows := make(chan string, 20)
		go func() {
			data := make([]byte, 4096)
			for {
				n, err := read.Read(data)
				if err != nil {
					close(rows)
					return
				}
				rows <- string(data[:n])
			}
		}()
		time.Sleep(300 * time.Millisecond)
		for _, name := range []string{"owl", "rabbit"} {
			f.ok("pet", name)
			select {
			case row := <-rows:
				if !strings.Contains(row, "pet") || asJSON && !strings.Contains(row, name) {
					t.Fatal(row)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("no row")
			}
		}
		f.quit()
		for range rows {
		}
		if code := <-done; code != exitDown {
			t.Fatal(code)
		}
	}
}
