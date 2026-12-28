package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// How long a test desk lives without news. Its first file save can take over
// 100 ms on a busy computer, and a desk that ran out by then never opens.
const slowStart = time.Second

func TestLeaseIsolation(t *testing.T) {
	db, err := store.Create(filepath.Join(t.TempDir(), "desk"), newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	var pipe bytes.Buffer
	a.display.pipe = &pipe
	call := func(path, key, body string, cookie bool) int {
		r := httptest.NewRequest("POST", origin+"/v2/"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pixel", key)
		if cookie {
			r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w.Code
	}
	if call("session", "open", a.grant, false) != 200 {
		t.Fatal("launch")
	}
	key, writer := a.display.key, a.write
	if call("lease", writer, "", true) != 403 || call("lease", key, "", false) != 403 || call("lease", key, "x", true) != 403 || call("commands", key, "", true) != 403 || call("save", key, "", true) != 403 || call("exit", writer, "", true) != 403 {
		t.Fatal("scope")
	}
	a.mu.Lock()
	response := make(chan int, 1)
	go func() { response <- call("lease", key, "", true) }()
	select {
	case status := <-response:
		if status != 204 {
			t.Fatal("heartbeat")
		}
	case <-time.After(time.Second):
		a.mu.Unlock()
		t.Fatal("blocked by storage")
	}
	a.mu.Unlock()
	if call("view", "view", "", true) != 200 || call("lease", key, "", true) != 403 || call("exit", key, "", true) != 403 || call("commands", writer, "", true) != 401 || call("save", writer, "", true) != 403 {
		t.Fatal("stale document")
	}
	key = a.display.key
	deadline := a.display.until
	if deadline.IsZero() || lifetime != 24*time.Second || a.display.accepts(key, true, deadline) || a.display.accepts(a.display.rotate(), true, deadline.Add(time.Second)) {
		t.Fatal("late renewal")
	}
	if db.View().Generation != 1 || pipe.Len() != 1 {
		t.Fatal("unexpected mutation")
	}
	if call("exit", a.display.key, "", true) != 204 {
		t.Fatal("exit after expiry")
	}
}

type fixture struct {
	flag, level, app string
	launcher         int // Looks at the front app that find the script launcher first.
	visit            int // The same, starting once the desk is open.
	failure          string
	attempts         int
	log              []string
	ready            chan struct{}
}

func fake() *fixture {
	return &fixture{flag: "0", level: "16", app: "com.lab126.KPPMainApp", ready: make(chan struct{})}
}
func (f *fixture) read(ctx context.Context, k string) (string, error) {
	if f.failure == k {
		return "", io.ErrUnexpectedEOF
	}
	switch k {
	case "state":
		return "active", nil
	case "isCharging":
		return "0", nil
	case "activeApp":
		if f.launcher > 0 {
			f.launcher--
			return scriptLauncher, nil
		}
		return f.app, nil
	case "battLevel":
		return f.level, nil
	case "preventScreenSaver":
		return f.flag, nil
	}
	panic("unexpected property")
}
func (f *fixture) sleep(context.Context) error { panic("unexpected power button") }
func (f *fixture) write(ctx context.Context, v string) error {
	f.log = append(f.log, v)
	if v == "0" {
		f.attempts++
		if f.failure == "restore" || f.failure == "retry" && f.attempts < 3 {
			return io.ErrUnexpectedEOF
		}
	}
	f.flag = v
	if v == "1" {
		if f.failure == "setter" {
			return io.ErrUnexpectedEOF
		}
		if f.failure == "readback" {
			f.flag = "0"
		}
		if f.failure == "battery" {
			f.level = "15"
		}
		if f.failure == "switch" {
			f.app = "other"
		}
		if f.failure == "script" {
			f.app = scriptLauncher
		}
		f.launcher = f.visit
		close(f.ready)
	}
	return nil
}
func (f *fixture) resize(ctx context.Context, v string) error {
	f.log = append(f.log, v)
	if f.failure == v {
		return io.ErrUnexpectedEOF
	}
	return nil
}

func TestWatchdogBoundaries(t *testing.T) {
	for _, tc := range []struct {
		failure, flag, level, log string
		want                      error
	}{
		{"", "0", "16", "enter 1 0 leave", nil},
		{"", "1", "16", "enter leave", nil},
		{"", "0", "15", "enter leave", nil},
		{"", "0", "101", "", unsafeDisplay},
		{"", "0", "junk", "", unsafeDisplay},
		{"", "?", "95", "", unsafeDisplay},
		{"activeApp", "0", "50", "", unsafeDisplay},
		{"battLevel", "0", "50", "", unsafeDisplay},
		{"preventScreenSaver", "0", "50", "", unsafeDisplay},
		{"enter", "0", "16", "enter leave", unsafeDisplay},
		{"setter", "0", "16", "enter 1 0 leave", unsafeDisplay},
		{"readback", "0", "16", "enter 1 0 leave", unsafeDisplay},
		{"switch", "0", "16", "enter 1 0 leave", unsafeDisplay},
		{"battery", "0", "16", "enter 1 0 leave", nil},
		{"retry", "0", "16", "enter 1 0 0 0 leave", nil},
		{"restore", "0", "16", "enter 1 0 0 0 leave", recoveryNeeded},
		{"leave", "0", "16", "enter 1 0 leave", recoveryNeeded},
	} {
		t.Run(tc.failure+tc.flag+tc.level, func(t *testing.T) {
			f := fake()
			f.failure = tc.failure
			f.flag = tc.flag
			f.level = tc.level
			marker := filepath.Join(t.TempDir(), "pending")
			r, w := io.Pipe()
			defer r.Close()
			defer w.Close()
			go w.Write([]byte{1})
			err := supervise(r, f, marker, slowStart, 5*time.Millisecond, time.Millisecond)
			if !errors.Is(err, tc.want) || strings.Join(f.log, " ") != tc.log {
				t.Fatalf("%v %v", err, f.log)
			}
			_, err = os.Stat(marker)
			if tc.want == recoveryNeeded {
				if err != nil {
					t.Fatal(err)
				}
				next := fake()
				if hold(context.Background(), next, marker, time.Second, time.Second, &policy{}) != recoveryNeeded || len(next.log) != 0 {
					t.Fatal("ambiguous state reused")
				}
			} else if !os.IsNotExist(err) {
				t.Fatal("stale marker")
			}
		})
	}
}

// A second tap on the tile while the desk opens must not close it.
func TestScriptLauncherPasses(t *testing.T) {
	old := launcherPause
	launcherPause = time.Millisecond
	defer func() { launcherPause = old }()
	for _, tc := range []struct {
		looks int
		log   string
		want  error
	}{{4, "enter 1 0 leave", nil}, {10, "enter 1 0 leave", nil}, {1000, "", unsafeDisplay}} {
		f := fake()
		f.launcher = tc.looks
		marker := filepath.Join(t.TempDir(), "pending")
		r, w := io.Pipe()
		go w.Write([]byte{1})
		err := supervise(r, f, marker, slowStart, 5*time.Millisecond, time.Millisecond)
		r.Close()
		w.Close()
		if !errors.Is(err, tc.want) || strings.Join(f.log, " ") != tc.log {
			t.Fatalf("%d looks: %v %v", tc.looks, err, f.log)
		}
	}
	// While the desk is open, a short visit passes and a stay ends it.
	for _, stay := range []bool{false, true} {
		f := fake()
		if stay {
			f.failure = "script"
		} else {
			f.visit = 5
		}
		marker := filepath.Join(t.TempDir(), "pending")
		r, w := io.Pipe()
		done := make(chan error, 1)
		go func() { done <- supervise(r, f, marker, 5*time.Second, 5*time.Millisecond, time.Millisecond) }()
		w.Write([]byte{1})
		<-f.ready
		var err error
		select {
		case err = <-done:
			if !stay {
				t.Fatal("a passing launcher closed the desk", err)
			}
		case <-time.After(300 * time.Millisecond):
			w.Close()
			err = <-done
			if stay {
				t.Fatal("the desk stayed under another script")
			}
		}
		r.Close()
		w.Close()
		if stay && !errors.Is(err, unsafeDisplay) || !stay && err != nil {
			t.Fatal(stay, err)
		}
	}
}

func TestWatchdogParentDeath(t *testing.T) {
	// A real writer process owns the last write handle. Killing it must cause
	// EOF immediately, well before the lease would otherwise expire.
	if os.Getenv("PIXEL_TEST_WRITER") == "yes" {
		os.Stdout.Write([]byte{1})
		time.Sleep(time.Minute)
		os.Exit(2)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestWatchdogParentDeath$")
	cmd.Env = append(os.Environ(), "PIXEL_TEST_WRITER=yes")
	r, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	f := fake()
	marker := filepath.Join(t.TempDir(), "pending")
	done := make(chan error, 1)
	go func() { done <- supervise(r, f, marker, lifetime, time.Second, time.Millisecond) }()
	select {
	case <-f.ready:
	case <-time.After(4 * time.Second):
		t.Fatal("did not enter")
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	select {
	case err = <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("orphaned override")
	}
	if err != nil || strings.Join(f.log, " ") != "enter 1 0 leave" {
		t.Fatal(err, f.log)
	}
}

type lostResponse struct{ *httptest.ResponseRecorder }

func (lostResponse) FlushError() error { return io.ErrClosedPipe }

func TestRecoveryExitLostResponse(t *testing.T) {
	a := newApp(nil)
	a.recovery = &recoveryNotice{Reason: "missing"}
	request := func(path, key, body string) *http.Request {
		r := httptest.NewRequest("POST", origin+"/v2/"+path, strings.NewReader(body))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pixel", key)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
		return r
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, request("session", "open", a.grant))
	if w.Code != 200 || a.display.key == "" {
		t.Fatal("recovery did not open")
	}
	out := lostResponse{httptest.NewRecorder()}
	a.ServeHTTP(out, request("exit", a.display.key, ""))
	if out.Code != 204 {
		t.Fatal("expected authorized exit")
	}
	select {
	case <-a.done:
	default:
		t.Fatal("lost exit response left helper alive")
	}
}

func TestNoInitialFrameReleasesWatchdog(t *testing.T) {
	f := fake()
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	marker := filepath.Join(t.TempDir(), "display.pending")
	go func() { done <- supervise(r, f, marker, 50*time.Millisecond, time.Second, time.Millisecond) }()
	select {
	case <-done:
		if _, e := os.Stat(marker); !os.IsNotExist(e) || len(f.log) != 0 {
			t.Fatal("touched display before first frame")
		}
	case <-time.After(time.Second):
		t.Fatal("watchdog still waiting after missing first frame")
	}
}

func TestDisplayMarkerBoot(t *testing.T) {
	const current = "568f6226-7ff0-44d6-834b-a293611ea87a"
	const prior = "458a1c74-d542-46f8-a13b-ee1e4973fa15"
	const legacy = "Check browser geometry and sleep state. Initial override 0\n"
	dir := t.TempDir()
	marker := filepath.Join(dir, "display.pending")
	old := bootIDPath
	defer func() { bootIDPath = old }()
	bootIDPath = filepath.Join(dir, "boot_id")
	if err := os.WriteFile(bootIDPath, []byte(prior+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	d := fake()
	d.failure = "leave"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-d.ready; cancel() }()
	if err := hold(ctx, d, marker, time.Millisecond, time.Millisecond, &policy{}); err != recoveryNeeded {
		t.Fatal(err)
	}
	data, err := os.ReadFile(marker)
	if err != nil || !strings.Contains(string(data), prior) || !strings.Contains(string(data), legacy) {
		t.Fatal(err, string(data))
	}
	for _, tc := range []struct {
		name, id, content string
		old, warn         bool
	}{
		{"reboot", current, string(data), false, false},
		{"same boot", prior, string(data), true, true},
		{"missing id", "", string(data), true, true},
		{"empty", current, "", false, true},
		{"empty before boot", current, "", true, false},
		{"legacy before boot", current, legacy, true, true},
		{"legacy this boot", current, legacy, false, true},
		{"cut short", current, string(data[:strings.Index(string(data), prior)+8]), true, true},
		{"unknown", current, "preserve", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(bootIDPath, []byte(tc.id+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(marker, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.old {
				if err := os.Chtimes(marker, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
					t.Fatal(err)
				}
			}
			if displayPending(marker) != tc.warn {
				t.Fatal("wrong recovery decision")
			}
			got, err := os.ReadFile(marker)
			if (tc.warn && (err != nil || string(got) != tc.content)) || (!tc.warn && !os.IsNotExist(err)) {
				t.Fatal("wrong marker contents", err, string(got))
			}
		})
	}
}

// Nothing on the Kindle has been changed when the marker cannot be made
// durable. Leaving it behind would refuse every later open until a restart.
func TestMarkerNotLeftWhenNothingChanged(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(dir, "display.pending")
	// The marker can be created, but its folder cannot be opened to sync it.
	if err := os.Chmod(dir, 0300); err != nil {
		t.Fatal(err)
	}
	f := fake()
	err := hold(context.Background(), f, marker, time.Millisecond, time.Millisecond, &policy{transitions: make(chan bool)})
	if os.Chmod(dir, 0700) != nil {
		t.Fatal("restore")
	}
	if !errors.Is(err, recoveryNeeded) || len(f.log) != 0 {
		t.Fatal(err, f.log)
	}
	if _, e := os.Lstat(marker); !os.IsNotExist(e) {
		t.Fatal("a marker was left though nothing was changed")
	}
	if displayPending(marker) {
		t.Fatal("the next open would be refused")
	}
}
