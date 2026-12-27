package main

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIsolation(t *testing.T) {
	for _, tc := range []struct {
		method, host, path, origin, action string
		code                               int
	}{
		{"GET", host, "/", "", "", 200},
		{"GET", host, "/desk", "", "", 404},
		{"GET", "other.invalid", "/", "", "", 403},
		{"POST", host, "/exit", "http://other.invalid", "exit", 403},
		{"POST", host, "/exit", origin, "", 403},
		{"POST", host, "/exit", origin, "exit", 204},
		{"POST", host, "/ready", origin, "ready", 204},
		{"POST", host, "/ready", "http://other.invalid", "ready", 403},
		{"POST", host, "/ready", origin, "exit", 403},
	} {
		done := make(chan struct{}, 1)
		r := httptest.NewRequest(tc.method, origin+tc.path, nil)
		r.Host = tc.host
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("X-Probe", tc.action)
		r.Header.Set("X-Probe-Run", "current-launch")
		w := httptest.NewRecorder()
		serve("current-launch", done, make(chan struct{}), func(string) {}).ServeHTTP(w, r)
		if w.Code != tc.code || (len(done) == 1) != (tc.code == 204 && tc.path == "/exit") {
			t.Errorf("%+v got %v", tc, w.Code)
		}
	}
}

func TestStorageCheck(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "state.A")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkStorage(root); err != nil {
		t.Fatal(err)
	}
	files, err := os.ReadDir(root)
	if err != nil || len(files) != 1 {
		t.Fatalf("unexpected artifacts: %v %v", files, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "original" {
		t.Fatal("existing data changed")
	}
}

func TestBoundedStartupReport(t *testing.T) {
	var events []string
	done := make(chan struct{}, 1)
	handler := serve("current-launch", done, make(chan struct{}), func(s string) { events = append(events, s) })
	for i := 0; i < 3; i++ {
		r := httptest.NewRequest("GET", origin+"/", nil)
		handler.ServeHTTP(httptest.NewRecorder(), r)
		r = httptest.NewRequest("POST", origin+"/ready", nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Probe", "ready")
		r.Header.Set("X-Probe-Run", "current-launch")
		handler.ServeHTTP(httptest.NewRecorder(), r)
	}
	if len(done) != 0 || len(events) != 2 || events[0] != "Received a request for the test page." || events[1] != "Test page JavaScript confirmed startup." {
		t.Fatal(events)
	}
}

func TestRejectedNavigationAndOpenPageDeadlines(t *testing.T) {
	done := make(chan struct{})
	started := make(chan struct{})
	if msg, err := waitForExit(done, started, nil, time.Millisecond, time.Second); err != nil || msg != "Test page did not confirm startup in time. Relaunch the check." {
		t.Fatal(msg, err)
	}
	close(started)
	if msg, err := waitForExit(done, started, nil, time.Millisecond, 10*time.Millisecond); err != nil || msg != "Ten-minute limit reached without a confirmed exit." {
		t.Fatal(msg, err)
	}
	close(done)
	if msg, err := waitForExit(done, started, nil, time.Second, time.Minute); err != nil || msg != "Browser requested exit." {
		t.Fatal(msg, err)
	}
}

func TestPageRequestAloneDoesNotExtendStartup(t *testing.T) {
	done, started := make(chan struct{}, 1), make(chan struct{})
	handler := serve("current-launch", done, started, func(string) {})
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", origin+"/", nil))
	select {
	case <-started:
		t.Fatal("request alone extended startup")
	default:
	}
	for _, from := range []string{"https://other.invalid", origin} {
		req := httptest.NewRequest("POST", origin+"/ready", nil)
		req.Header.Set("X-Probe", "ready")
		req.Header.Set("X-Probe-Run", "current-launch")
		req.Header.Set("Origin", from)
		handler.ServeHTTP(httptest.NewRecorder(), req)
		select {
		case <-started:
			if from != origin {
				t.Fatal("accepted rejected signal")
			}
		default:
			if from == origin {
				t.Fatal("missed valid startup")
			}
		}
	}
}

func TestStaleProbeCannotControlNewLaunch(t *testing.T) {
	done, started := make(chan struct{}, 1), make(chan struct{})
	h := serve("current-launch", done, started, func(string) {})
	for _, action := range []string{"ready", "exit"} {
		r := httptest.NewRequest("POST", origin+"/"+action, nil)
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Probe", action)
		r.Header.Set("X-Probe-Run", "previous-launch")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Errorf("stale %s accepted", action)
		}
	}
	select {
	case <-started:
		t.Fatal("stale startup")
	case <-done:
		t.Fatal("stale exit")
	default:
	}
}

func TestExitWinsAtDeadline(t *testing.T) {
	done, started := make(chan struct{}), make(chan struct{})
	close(done)
	for i := 0; i < 100; i++ {
		if i == 50 {
			close(started)
		}
		if msg, err := waitForExit(done, started, nil, 0, 0); err != nil || msg != "Browser requested exit." {
			t.Fatal(msg, err)
		}
	}
}
