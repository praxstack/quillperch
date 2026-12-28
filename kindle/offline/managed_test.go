package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kindle-desk/panel/internal/managed"
)

func managedFixture(t *testing.T) *atomic.Bool {
	t.Helper()
	old := currentPolicy
	t.Cleanup(func() { currentPolicy = old })
	var blocked atomic.Bool
	currentPolicy = func() managed.Policy {
		if blocked.Load() {
			return managed.Policy{Status: "untrusted", Reason: "The file cannot be trusted.", Settings: managed.Settings{Connectors: []string{}}}
		}
		return managed.Policy{Status: "missing", Settings: managed.Settings{Pairing: true, Markdown: true, MCP: true, Screenshots: true}}
	}
	return &blocked
}

func TestManagedConnectorPause(t *testing.T) {
	blocked := managedFixture(t)
	a, _ := fixtureConnect(t)
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	connectCall(t, a, connectRequest{Action: "add", ID: "notes", Folder: folder})
	config := filepath.Join(a.dir, "notes.json")
	before, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	blocked.Store(true)
	for _, action := range []string{"check", "remove", "show", "suggest", "inspect", "add", "pick"} {
		w := call(a, "POST", "/v2/connect", a.write, encoded(connectRequest{Action: action, ID: "notes", Folder: folder}))
		if w.Code != 403 || !strings.Contains(w.Body.String(), "cannot be trusted") {
			t.Fatalf("%s: %d %s", action, w.Code, w.Body)
		}
	}
	w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"list"}`))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "cannot be trusted") || !strings.Contains(w.Body.String(), managed.Disabled) || strings.Contains(w.Body.String(), folder) {
		t.Fatal(w.Body)
	}
	reader := liveApp(t)
	reader.takeConnectorStatus(a.connectorStatus())
	if (*reader.readerConnectors.Load())["notes"] != managed.Disabled {
		t.Error("reader was told to use a blocked link")
	}
	if _, err := a.notes(noteRequest{Action: "status"}); err == nil {
		t.Error("background folder read")
	}
	if a.timerAllowed() {
		t.Error("external timer still allowed")
	}
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{Text: "Keep"}}
	a.connectors.native = func(string, string, string) (nativeResult, error) {
		t.Fatal("blocked refresh")
		return nativeResult{}, nil
	}
	c.refresh(true)
	_ = c.deliver()
	if len(c.cfg.Picks) != 1 {
		t.Error("lost queued task")
	}
	edit(t, a, priority("Study"))
	after, err := os.ReadFile(config)
	if err != nil || string(after) != string(before) {
		t.Error("changed the folder link")
	}
	blocked.Store(false)
	if v := connectCall(t, a, connectRequest{Action: "check", ID: "notes"}); !v.Enabled || v.Target != folder {
		t.Fatal(v)
	}
}

func TestManagedControl(t *testing.T) {
	blocked := managedFixture(t)
	blocked.Store(true)
	a, _ := fixtureConnect(t)
	mux := a.controlRoutes()
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/notes", `{"action":"status"}`}, {"POST", "/pair", `{"action":"start","replace":true}`}, {"GET", "/screenshot", ""},
		{"POST", "/calendar", `{"action":"status"}`}, {"POST", "/reminders", `{"action":"list"}`}, {"PUT", "/agenda", "{}"},
		{"POST", "/connect", `{"action":"check","id":"calendars"}`}, {"POST", "/calendar-access", ""},
	} {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if w.Code != 403 || !strings.Contains(w.Body.String(), managed.Disabled) {
			t.Errorf("%s %d %s", tc.path, w.Code, w.Body)
		}
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/state", nil))
	if w.Code != 200 || !json.Valid(w.Body.Bytes()) {
		t.Fatal("local state unavailable")
	}
	if (&hub{a: a}).saveScreen(nil, time.Now()) != 403 {
		t.Error("accepted a screen")
	}
	blocked.Store(false)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("POST", "/calendar-access", nil))
	if w.Code != 204 {
		t.Error("calendar access did not resume", w.Code)
	}
	folder := t.TempDir()
	notes := func(action string, want int) {
		t.Helper()
		q := noteRequest{Action: action, Folder: folder}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/notes", strings.NewReader(string(encoded(q)))))
		if w.Code != want || want == 200 && !strings.Contains(w.Body.String(), folder) {
			t.Fatalf("notes %s: %d %s", action, w.Code, w.Body)
		}
	}
	notes("link", 200)
	blocked.Store(true)
	notes("unlink", 403)
	blocked.Store(false)
	notes("status", 200)
}

func TestManagedSyncResumes(t *testing.T) {
	blocked := managedFixture(t)
	p := newSyncPair(t, newDesk(deskNow()), newDesk(deskNow()))
	p.meet()
	blocked.Store(true)
	edit(t, p.mac, priority("Stay local"))
	if p.mac.peerNews() != "managed" {
		t.Error("the desk must explain why sync has stopped")
	}
	if err := linkTool([]string{"create", "-home", filepath.Join(t.TempDir(), "identity"), "-role", "mac"}); err == nil || !strings.Contains(err.Error(), managed.Disabled) {
		t.Error("manual pairing was not refused", err)
	}
	if p.macPeer.usable() || p.readerPeer.usable() || p.twin.round(context.Background()) == nil {
		t.Fatal("blocked pair exchanged data")
	}
	if !p.macPeer.active() || !p.readerPeer.active() {
		t.Fatal("pair was lost")
	}
	blocked.Store(false)
	if !strings.Contains(string(p.meet().State), "Stay local") {
		t.Fatal("saved task did not sync")
	}
}

func TestManagedIndividualRules(t *testing.T) {
	old := currentPolicy
	defer func() { currentPolicy = old }()
	p := managed.Policy{Status: "valid", Settings: managed.Settings{Pairing: true, Markdown: true, Screenshots: true}}
	currentPolicy = func() managed.Policy { return p }
	a, _ := fixtureConnect(t)
	for _, c := range a.connectors.rows {
		if c.permitted() != (c.view.Command == "") {
			t.Errorf("wrong setup rule for %s", c.view.ID)
		}
	}
	p.MCP = true
	p.Markdown = false
	if a.connectors.byID("notes").permitted() || !a.connectors.byID("calendars").permitted() {
		t.Fatal("folder rule affected the wrong rows")
	}
	p.Connectors = []string{"ics"}
	if a.connectors.byID("calendars").permitted() || !a.connectors.byID("ics").permitted() {
		t.Fatal("calendar sources must be separate")
	}
}

// The Kindle keeps its file and sends it once the rule lifts.
func TestManagedHighlights(t *testing.T) {
	blocked := managedFixture(t)
	a, _ := fixtureConnect(t)
	a.highlightsOn(true)
	if err := a.takeHighlights("1-1", nil); err != nil {
		t.Fatal(err)
	}
	blocked.Store(true)
	if _, _, _, on := a.highlights(); on || a.takeHighlights("2-2", nil) == nil {
		t.Fatal("read or took highlights against the rule")
	}
	blocked.Store(false)
	if _, tag, _, on := a.highlights(); !on || tag != "1-1" {
		t.Fatal("the saved copy did not come back", tag)
	}
}

func TestManagedTimer(t *testing.T) {
	blocked := managedFixture(t)
	a := liveApp(t)
	if !needsTimerOptIn(plainFinish(25, false, deskToday())) {
		t.Error("changed the socket opt-in check without managed settings")
	}
	blocked.Store(true)
	refused(t, a, "external timer", followOp("focus", time.Now().UnixMilli()+570000, 600, 90, false, 10))
	b := openDesk(t, filepath.Join(t.TempDir(), "desk"), deskFrom(t, map[string]any{"end": time.Now().Add(-time.Second).UnixMilli()}))
	w := httptest.NewRecorder()
	ops := []fields{sampleNow(), plainFinish(25, false, deskToday())}
	b.controlRoutes().ServeHTTP(w, httptest.NewRequest("POST", "/ops", strings.NewReader(string(encoded(ops)))))
	if w.Code != 200 {
		t.Fatalf("local clock could not finish: %d %s", w.Code, w.Body)
	}
}
