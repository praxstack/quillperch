package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixtureConnect(t *testing.T) (*app, map[string]string) {
	a := liveApp(t)
	a.connectors = newConnectors(a)
	keys := map[string]string{}
	a.connectors.key = func(action, id, value string) (string, error) {
		switch action {
		case "put":
			keys[id] = value
		case "delete":
			delete(keys, id)
		}
		return keys[id], nil
	}
	a.connectors.home = t.TempDir()
	return a, keys
}

func connectCall(t *testing.T, a *app, q connectRequest) connectorView {
	t.Helper()
	w := call(a, "POST", "/v2/connect", a.write, encoded(q))
	var reply struct{ Connector connectorView }
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &reply) != nil || reply.Connector.ID != q.ID {
		t.Fatal(q.Action, q.ID, w.Code, w.Body.String())
	}
	return reply.Connector
}

func TestConnectPanelAndReader(t *testing.T) {
	a, _ := fixtureConnect(t)
	list := []byte(`{"action":"list"}`)
	if call(a, "POST", "/v2/connect", "bad", list).Code != 403 {
		t.Fatal("write token")
	}
	w := call(a, "POST", "/v2/connect", a.write, list)
	if w.Code != 200 || strings.Count(w.Body.String(), `"status":`) != 10 {
		t.Fatal(w.Code, w.Body)
	}
	folder := t.TempDir()
	v := connectCall(t, a, connectRequest{ID: "notes", Action: "add", Folder: folder})
	if v.Status != "connected" || v.Last == 0 {
		t.Fatal(v)
	}
	reader := liveApp(t)
	reader.takeConnectorStatus(a.connectorStatus())
	w = call(reader, "POST", "/v2/connect", reader.write, list)
	if !strings.Contains(w.Body.String(), `"connected"`) || strings.Contains(w.Body.String(), folder) || strings.Contains(w.Body.String(), "command") {
		t.Fatal(w.Body)
	}
	if call(reader, "POST", "/v2/connect", reader.write, []byte(`{"id":"notes","action":"remove"}`)).Code == 200 {
		t.Fatal("reader changed settings")
	}
	connectCall(t, a, connectRequest{ID: "notes", Action: "remove"})
	if _, err := os.Stat(filepath.Join(folder, "Pixel", deskToday()+".md")); err != nil {
		t.Fatal(err)
	}
}

func TestConnectTasks(t *testing.T) {
	a, keys := fixtureConnect(t)
	closed := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer private" {
			t.Error("authorization")
		}
		switch r.URL.Path {
		case "/tasks/filter":
			if r.URL.Query().Get("query") != "today" {
				t.Error("today")
			}
			fmt.Fprint(w, `{"results":[{"id":"T1","content":"<Read>"},{"id":"T2","content":"More"}]}`)
		case "/tasks/T1/close":
			closed++
			w.WriteHeader(204)
		default:
			t.Error(r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := a.connectors.byID("todoist")
	c.base = srv.URL
	edit(t, a, priority("Keep"))
	v := connectCall(t, a, connectRequest{ID: "todoist", Action: "add", Secret: "private"})
	if len(v.Items) != 2 || len(keys) != 1 || strings.Contains(string(encoded(v)), "private") {
		t.Fatal("tasks or secret")
	}
	connectCall(t, a, connectRequest{ID: "todoist", Action: "pick", Target: "T1"})
	s := noteState(t, a)
	if string(s["tasks"]) != string(encoded([]string{"Keep", "<Read>", "", ""})) {
		t.Fatal(string(s["tasks"]))
	}
	edit(t, a, fields{"kind": encoded("SetDone"), "index": encoded(1), "value": encoded(true), "day": s["day"]})
	connectCall(t, a, connectRequest{ID: "todoist", Action: "check"})
	if closed != 0 {
		t.Fatal("check wrote remotely")
	}
	c.refresh(true)
	c.refresh(true)
	if closed != 1 {
		t.Fatal(closed)
	}
	connectCall(t, a, connectRequest{ID: "todoist", Action: "remove"})
	if len(keys) != 0 || string(noteState(t, a)["tasks"]) != string(s["tasks"]) {
		t.Fatal("disconnect")
	}
}

func TestConnectNotion(t *testing.T) {
	a, _ := fixtureConnect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Notion-Version") != "2026-12-01" {
			t.Error("version")
		}
		var q map[string]any
		json.NewDecoder(r.Body).Decode(&q)
		switch r.URL.Path {
		case "/search":
			fmt.Fprint(w, `{"results":[{"id":"db","title":[{"plain_text":"Study"}]}]}`)
		case "/data_sources/db/query":
			if !strings.Contains(fmt.Sprint(q), deskToday()) || !strings.Contains(fmt.Sprint(q), "Done") {
				t.Error(q)
			}
			fmt.Fprint(w, `{"results":[{"id":"p","properties":{"Task":{"type":"title","title":[{"plain_text":"Read"}]}}}]}`)
		case "/pages/p":
			if r.Method != "PATCH" || !strings.Contains(fmt.Sprint(q), "checkbox:true") {
				t.Error(q)
			}
			fmt.Fprint(w, "{}")
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	c := a.connectors.byID("notion")
	c.base = srv.URL
	v := connectCall(t, a, connectRequest{ID: "notion", Action: "add", Secret: "token"})
	if len(v.Choices) != 1 || v.Choices[0].Name != "Study" {
		t.Fatal(v)
	}
	v = connectCall(t, a, connectRequest{ID: "notion", Action: "add", Target: "db"})
	if len(v.Items) != 1 || v.Items[0].Name != "Read" {
		t.Fatal(v)
	}
	if err := c.complete("p"); err != nil {
		t.Fatal(err)
	}
}

func TestConnectIsolation(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("todoist")
	c.mu.Lock()
	defer c.mu.Unlock()
	v := connectCall(t, a, connectRequest{ID: "kitestring", Action: "check"})
	if v.Status == "connected" || connectorDelay(2) <= connectorDelay(1) || connectorDelay(32) > time.Hour {
		t.Fatal(v)
	}
	if w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"list"}`)); w.Code != 200 {
		t.Fatal(w.Code)
	}
}

func TestConnectCalendarAndReminderConsent(t *testing.T) {
	a, _ := fixtureConnect(t)
	asked := 0
	a.connectors.native = func(kind, action, target string) (nativeResult, error) {
		if action == "allow" {
			asked++
		}
		if kind == "calendar" {
			return nativeResult{Access: "allowed", Calendars: []connectChoice{{ID: "a", Name: "Math", Account: "College", Shared: true}}}, nil
		}
		return nativeResult{Access: "allowed", Choices: []connectChoice{{ID: "r", Name: "Work"}}}, nil
	}
	v := connectCall(t, a, connectRequest{ID: "calendars", Action: "check"})
	if v.Status != "connected" || len(v.Choices) != 1 || !v.Choices[0].Shared {
		t.Fatal(v)
	}
	connectCall(t, a, connectRequest{ID: "reminders", Action: "check"})
	if asked != 0 {
		t.Fatal("prompt without tap")
	}
	v = connectCall(t, a, connectRequest{ID: "reminders", Action: "add"})
	if asked != 1 || len(v.Choices) != 1 {
		t.Fatal(v)
	}
}

func TestConnectMCPSetup(t *testing.T) {
	a, _ := fixtureConnect(t)
	home := a.connectors.home
	os.Mkdir(filepath.Join(home, ".codex"), 0700)
	writeMD(t, filepath.Join(home, ".codex/config.toml"), "[mcp_servers.pixel-desk]\ncommand = \"/bin/pixel\"\nargs = [\"mcp\"]\n")
	writeMD(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"pixel-desk":{"command":"pixel","args":["mcp"]}}}`)
	for _, id := range []string{"claude", "codex"} {
		v := connectCall(t, a, connectRequest{ID: id, Action: "check"})
		if v.Status != "connected" || !strings.Contains(v.Command, id+" mcp add") {
			t.Fatal(v)
		}
	}
	// A Windows path has backslashes and ends in .exe.
	writeMD(t, filepath.Join(home, ".codex/config.toml"), "[mcp_servers.pixel-desk]\ncommand = 'C:\\Quillperch\\pixel.exe'\nargs = [\"mcp\"]\n")
	writeMD(t, filepath.Join(home, ".claude.json"), `{"mcpServers":{"pixel-desk":{"command":"C:\\Quillperch\\pixel.exe","args":["mcp"]}}}`)
	for _, id := range []string{"claude", "codex"} {
		if v := connectCall(t, a, connectRequest{ID: id, Action: "check"}); v.Status != "connected" {
			t.Error(id, v)
		}
	}
	writeMD(t, filepath.Join(home, ".codex/config.toml"), "[mcp_servers.pixel-desk]\ncommand = \"/bin/notpixel\"\nargs = [\"mcp\"]\n")
	if v := connectCall(t, a, connectRequest{ID: "codex", Action: "check"}); v.Status == "connected" {
		t.Error("took another program for pixel")
	}
}

func TestConnectTimerGate(t *testing.T) {
	a, _ := fixtureConnect(t)
	a.connectors.desktop = true
	// KiteString can also start the desk's own lengths without Follow, so it has
	// to be told, and not just miss the feature as with an older desk.
	features := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		a.controlRoutes().ServeHTTP(w, httptest.NewRequest("GET", "/status", nil))
		var got struct{ Features []string }
		if json.Unmarshal(w.Body.Bytes(), &got) != nil || !slices.Equal(got.Features, []string{want}) {
			t.Fatal("wrong features", want, w.Body)
		}
	}
	if a.timerAllowed() {
		t.Fatal("timer on before opt in")
	}
	features("timer-off")
	file := filepath.Join(a.connectors.home, "Applications/Kitestring.app/Contents/MacOS/Kitestring")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	writeMD(t, file, "test")
	connectCall(t, a, connectRequest{ID: "kitestring", Action: "add"})
	if !a.timerAllowed() {
		t.Fatal("timer off after opt in")
	}
	features("follow")
	connectCall(t, a, connectRequest{ID: "kitestring", Action: "remove"})
	if a.timerAllowed() {
		t.Fatal("timer still on")
	}
	features("timer-off")
	if v := a.connectors.byID("kitestring").view; v.Write == "Nothing" {
		t.Fatal("the card hides that KiteString works the desk's timer")
	}
}

func TestConnectNativeRouteSeparation(t *testing.T) {
	a := liveApp(t)
	for _, tc := range [][2]string{{"/calendar", "complete"}, {"/reminders", "share"}} {
		w := httptest.NewRecorder()
		a.controlRoutes().ServeHTTP(w, httptest.NewRequest("POST", tc[0], strings.NewReader(`{"action":"`+tc[1]+`","target":"a"}`)))
		if w.Code != 422 {
			t.Fatal(w.Code)
		}
	}
}

func TestConnectCalendarLastSuccess(t *testing.T) {
	a, _ := fixtureConnect(t)
	a.connectors.native = func(kind, action, target string) (nativeResult, error) {
		return nativeResult{Access: "allowed", Calendars: []connectChoice{{ID: "a", Shared: true}}, Last: 123}, nil
	}
	v := connectCall(t, a, connectRequest{ID: "calendars", Action: "check"})
	if v.Last != 123 {
		t.Fatal("checking permission is not a sync", v.Last)
	}
}

func TestConnectReadOnlyCheckAndDraft(t *testing.T) {
	a, _ := fixtureConnect(t)
	root := t.TempDir()
	connectCall(t, a, connectRequest{ID: "notes", Action: "add", Folder: root})
	file := filepath.Join(root, "Pixel", deskToday()+".md")
	before := readMD(t, file)
	edit(t, a, priority("Saved"))
	connectCall(t, a, connectRequest{ID: "notes", Action: "check"})
	if readMD(t, file) != before {
		t.Fatal("a read only check changed the note")
	}
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.view.Items = []connectChoice{{ID: "t", Name: "Next"}}
	edit(t, a, fields{"kind": encoded("SaveDraft"), "name": encoded("task1"), "value": encoded(map[string]string{"day": deskToday(), "value": "Draft"})})
	connectCall(t, a, connectRequest{ID: "reminders", Action: "pick", Target: "t"})
	s := noteState(t, a)
	if !strings.Contains(string(s["drafts"]), "Draft") || string(s["tasks"]) != `["Saved","","Next",""]` {
		t.Fatal(s)
	}
}

func TestConnectReflectedSecret(t *testing.T) {
	a, _ := fixtureConnect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[{"id":"task","content":"Bearer secretvalue"}]}`)
	}))
	defer srv.Close()
	c := a.connectors.byID("todoist")
	c.base = srv.URL
	v := connectCall(t, a, connectRequest{ID: "todoist", Action: "add", Secret: "secretvalue"})
	if strings.Contains(string(encoded(v)), "secretvalue") {
		t.Fatal("secret in response")
	}
}

func TestConnectReminderRefusal(t *testing.T) {
	a, _ := fixtureConnect(t)
	a.connectors.native = func(kind, action, target string) (nativeResult, error) { return nativeResult{Access: "refused"}, nil }
	c := a.connectors.byID("reminders")
	if c.complete("id") == nil {
		t.Fatal("lost a tick after refusal")
	}
}

func TestConnectStatusAcrossSync(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.mac.connectors = newConnectors(p.mac)
	connectCall(t, p.mac, connectRequest{ID: "notes", Action: "add", Folder: t.TempDir()})
	p.meet()
	states := p.reader.readerConnectors.Load()
	if states == nil || (*states)["notes"] != "connected" {
		t.Fatal("missing status")
	}
	if strings.Contains(string(p.desk(p.reader).State), "connector") {
		t.Fatal("changed synced desk schema")
	}
}

func TestConnectReadOnlyFeedProbe(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("ics")
	c.fetch = func(string) (string, error) { return "BEGIN:VCALENDAR\nEND:VCALENDAR", nil }
	connectCall(t, a, connectRequest{Action: "add", ID: "ics", Name: "Course", Secret: "https://example.org/link"})
	before, _ := loadAgenda(a.dir)
	connectCall(t, a, connectRequest{Action: "inspect", ID: "ics"})
	after, _ := loadAgenda(a.dir)
	if string(before) != string(after) {
		t.Fatal("read only probe updated agenda")
	}
}

func TestConnectTaskRetired(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Target = "list"
	c.view.Items = []connectChoice{{ID: "id", Name: "Read"}}
	c.native = func(kind, action, target string) (nativeResult, error) {
		if action == "complete" {
			t.Fatal("replaced priority must never complete an item")
		}
		return nativeResult{Access: "allowed"}, nil
	}
	connectCall(t, a, connectRequest{Action: "pick", ID: "reminders", Target: "id"})
	edit(t, a, priority("Study"), fields{"kind": encoded("SetDone"), "index": encoded(0), "day": encoded(deskToday()), "value": encoded(true)})
	if c.deliver() != nil || len(c.cfg.Picks) != 0 {
		t.Fatal("stale match")
	}
}

func TestConnectCalendarDisconnectStopsReading(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("calendars")
	reads := 0
	c.native = func(kind, action, target string) (nativeResult, error) {
		if action == "list" {
			reads++
		}
		return nativeResult{Access: "allowed"}, nil
	}
	connectCall(t, a, connectRequest{Action: "remove", ID: "calendars"})
	c.refresh(true)
	if reads != 0 {
		t.Fatal("calendar read after disconnect")
	}
}

func TestConnectListKeepsDetailsPrivate(t *testing.T) {
	a, _ := fixtureConnect(t)
	folder := t.TempDir()
	connectCall(t, a, connectRequest{ID: "notes", Action: "add", Folder: folder})
	w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"list"}`))
	if strings.Contains(w.Body.String(), folder) {
		t.Fatal("list revealed the notes folder")
	}
}

// Reduced from https://developers.notion.com/reference/data-source.
// A schema has a title object. The data source name is a rich text array.
func TestNotionSchema(t *testing.T) {
	a, _ := fixtureConnect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"object":"list","results":[{"object":"data_source","id":"248104cd-477e-80af-bc30-000bd28de8f9","title":[{"type":"text","plain_text":"Can I create a URL property"}],"properties":{"Name":{"id":"title","name":"Name","type":"title","title":{}}}}],"next_cursor":null}`)
	}))
	defer srv.Close()
	a.connectors.byID("notion").base = srv.URL
	v := connectCall(t, a, connectRequest{Action: "add", ID: "notion", Secret: "secret"})
	if len(v.Choices) != 1 || v.Choices[0].Name != "Can I create a URL property" {
		t.Fatal(v)
	}
}

func tickPick(i int, day string) fields {
	return fields{"kind": encoded("SetDone"), "day": encoded(day), "index": encoded(i), "value": encoded(true)}
}

func TestTodoistAmbiguousClose(t *testing.T) {
	for _, tc := range []struct {
		result string
		closes int
	}{
		{`{"id":"a","checked":false,"due":{"date":"2026-03-02"}}`, 1},
		{`{"id":"a","checked":true,"due":{"date":"2026-03-01"}}`, 1},
		{`{"id":"a","checked":false,"due":{"date":"2026-03-01"}}`, 2},
	} {
		t.Run(tc.result, func(t *testing.T) {
			a, _ := fixtureConnect(t)
			c := a.connectors.byID("todoist")
			closes, reads := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/tasks/filter":
					fmt.Fprint(w, `{"results":[{"id":"a","content":"Read","due":{"date":"2026-03-01"}}]}`)
				case "/tasks/a":
					reads++
					fmt.Fprint(w, tc.result)
				case "/tasks/a/close":
					raw, _ := os.ReadFile(c.file)
					for _, want := range []string{`"Attempted":true`, `"Done":true`, `"Due":"2026-03-01"`} {
						if !strings.Contains(string(raw), want) {
							t.Error("not saved before close", want)
						}
					}
					closes++
					if closes == 1 {
						w.WriteHeader(502)
					}
				default:
					t.Error(r.URL.Path)
				}
			}))
			defer srv.Close()
			c.base = srv.URL
			connectCall(t, a, connectRequest{ID: "todoist", Action: "add", Secret: "secret"})
			if err := c.pick("a"); err != nil {
				t.Fatal(err)
			}
			edit(t, a, tickPick(0, deskToday()))
			c.refresh(true)
			fresh := newConnectors(a).byID("todoist")
			fresh.key = c.key
			fresh.base = srv.URL
			fresh.refresh(true)
			if closes != tc.closes || reads != 1 || len(fresh.cfg.Picks) != 0 {
				t.Fatal(closes, reads, fresh.cfg.Picks)
			}
		})
	}
}

func TestIndependentTicks(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("todoist")
	closed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tasks/filter":
			fmt.Fprint(w, `{"results":[{"id":"a","content":"A\u0000\u202eB\u2066\nC"}]}`)
		case "/tasks/gone/close":
			w.WriteHeader(404)
		case "/tasks/wait/close":
			w.WriteHeader(503)
		case "/tasks/a/close":
			closed = true
		default:
			t.Error(r.URL.Path)
		}
	}))
	defer srv.Close()
	c.base = srv.URL
	v := connectCall(t, a, connectRequest{ID: "todoist", Action: "add", Secret: "secret"})
	if len(v.Items) != 1 || v.Items[0].Name != "AB C" {
		t.Error(v.Items)
	}
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}, {ID: "wait", Name: "Work"}, {ID: "gone", Name: "Gone"}}
	for i, id := range []string{"a", "wait", "gone"} {
		if err := c.pick(id); err != nil {
			t.Fatal(err)
		}
		edit(t, a, tickPick(i, deskToday()))
	}
	c.refresh(true)
	if !closed || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].ID != "wait" || len(c.view.Items) != 1 || !strings.Contains(string(encoded(c.view)), "That task is no longer there.") {
		t.Fatal(c.cfg.Picks, c.view)
	}
}

func TestLateTick(t *testing.T) {
	for _, mode := range []string{"retry", "reader", "rolled reader", "local"} {
		t.Run(mode, func(t *testing.T) {
			day := time.Now().AddDate(0, 0, -1)
			old := day.Format(time.DateOnly)
			raw := deskFrom(t, map[string]any{"day": old, "tasks": []string{"Study", "", "", ""}})
			p := newSyncPair(t, raw, raw)
			p.meet()
			p.mac.connectors = newConnectors(p.mac)
			c := p.mac.connectors.byID("reminders")
			c.cfg.Enabled = true
			c.cfg.Picks = []taskPick{{ID: "t", Day: old, Text: "Study", Index: 0}}
			calls := 0
			c.native = func(kind, action, target string) (nativeResult, error) {
				calls++
				if mode == "retry" && calls == 1 {
					return nativeResult{}, errConnect
				}
				return nativeResult{Access: "allowed"}, nil
			}
			if mode == "retry" || mode == "local" {
				edit(t, p.mac, tickPick(0, old))
				if mode == "retry" && c.deliver() == nil {
					t.Fatal("wanted failure")
				}
			} else {
				edit(t, p.reader, tickPick(0, old))
			}
			edit(t, p.mac, rollTo(deskToday()))
			if strings.Contains(mode, "reader") {
				if err := c.deliver(); err != nil {
					t.Fatal(err)
				}
				if mode == "rolled reader" {
					edit(t, p.reader, rollTo(deskToday()))
				}
				p.meet()
			}
			if err := c.deliver(); err != nil {
				t.Fatal(err)
			}
			want := 1
			if mode == "retry" {
				want++
			}
			if calls != want || len(c.cfg.Picks) != 0 {
				t.Fatal(calls, c.cfg.Picks)
			}
		})
	}
}

func TestMissingReminder(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.view.Items = []connectChoice{{ID: "a", Name: "Task"}}
	if err := c.pick("a"); err != nil {
		t.Fatal(err)
	}
	edit(t, a, tickPick(0, deskToday()))
	c.native = func(string, string, string) (nativeResult, error) { return nativeResult{Error: "missing"}, errConnect }
	if c.deliver() != nil || len(c.cfg.Picks) != 0 || !strings.Contains(string(encoded(c.view)), "That task is no longer there.") {
		t.Fatal(c.cfg.Picks, c.view)
	}
}

func TestLocalRetry(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("notes")
	writeMD(t, filepath.Join(a.dir, "notes.json"), "{")
	for i := 0; i < 3; i++ {
		before := time.Now()
		c.refresh(true)
		if c.view.Status != attention || c.next.Before(before.Add(10*time.Second)) || c.next.After(time.Now().Add(10*time.Second)) {
			t.Fatal(c.view.Status, time.Until(c.next))
		}
	}
}

func TestDamagedSettings(t *testing.T) {
	a, keys := fixtureConnect(t)
	file := a.connectors.byID("todoist").file
	broken := `{"Enabled":true,"Picks":[{"Text":"Keep this"}`
	writeMD(t, file, broken)
	key := a.connectors.key
	a.connectors = newConnectors(a)
	a.connectors.key = key
	keys["todoist"] = "leftover"
	for i := 0; i < 2; i++ {
		w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"list"}`))
		if strings.Contains(w.Body.String(), "set aside") != (i == 0) || strings.Contains(w.Body.String(), "Keep this") {
			t.Error(w.Body)
		}
	}
	w := call(a, "POST", "/v2/connect", a.write, []byte(`{"id":"todoist","action":"show"}`))
	if !strings.Contains(w.Body.String(), `"canRemove":true`) || strings.Contains(w.Body.String(), "leftover") {
		t.Error(w.Body)
	}
	paths, _ := filepath.Glob(file + ".*")
	if len(paths) != 1 || readMD(t, paths[0]) != broken {
		t.Error(paths)
	}
	connectCall(t, a, connectRequest{Action: "remove", ID: "todoist"})
	if len(keys) != 0 || readMD(t, paths[0]) != broken {
		t.Fatal("leftover key or lost file")
	}
}

func TestCalendarSwitchFromWindow(t *testing.T) {
	a, _ := fixtureConnect(t)
	on := false
	c := a.connectors.byID("calendars")
	c.native = func(kind, action, target string) (nativeResult, error) {
		var v nativeResult
		json.Unmarshal([]byte(fmt.Sprintf(`{"access":"allowed","enabled":%t,"calendars":[{"id":"a","shared":%t}]}`, on, on)), &v)
		return v, nil
	}
	connectCall(t, a, connectRequest{ID: "calendars", Action: "remove"})
	for _, value := range []bool{true, false} {
		on = value
		v := connectCall(t, a, connectRequest{ID: "calendars", Action: "check"})
		if v.Enabled != on || (v.Status == "connected") != on {
			t.Error(v)
		}
	}
	if _, err := os.Stat(c.file); !os.IsNotExist(err) {
		t.Error("second calendar setting")
	}
}

func TestReminderPrompt(t *testing.T) {
	a, _ := fixtureConnect(t)
	prompted := false
	a.connectors.native = func(kind, action, target string) (nativeResult, error) {
		if action == "allow" {
			if prompted {
				t.Error("asked twice")
			}
			prompted = true
			return nativeResult{Access: "ask"}, nil
		}
		return nativeResult{Access: "allowed", Choices: []connectChoice{{ID: "one", Name: "Work"}}}, nil
	}
	v := connectCall(t, a, connectRequest{ID: "reminders", Action: "add"})
	if v.Enabled || len(v.Choices) > 0 {
		t.Error("must wait for permission", v)
	}
	v = connectCall(t, a, connectRequest{ID: "reminders", Action: "check"})
	if !prompted || !v.Enabled || len(v.Choices) != 1 {
		t.Fatal(v)
	}
}

func TestMarkdownFolderOffer(t *testing.T) {
	a, _ := fixtureConnect(t)
	home := a.connectors.home
	a.connectors.desktop = true
	path := filepath.Join(home, "Documents", "Course")
	if err := os.MkdirAll(filepath.Join(path, ".obsidian"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"show", "inspect", "check"} {
		v := connectCall(t, a, connectRequest{ID: "notes", Action: action})
		if v.Suggestion != "" || v.Path != "" {
			t.Error(action, v)
		}
	}
	w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"suggest","id":"notes"}`))
	if !strings.Contains(w.Body.String(), path) || !strings.Contains(w.Body.String(), "~/Documents/Course") {
		t.Error(w.Body)
	}
	if _, err := os.Stat(filepath.Join(path, "Pixel")); !os.IsNotExist(err) {
		t.Error("offer wrote to folder")
	}
	v := connectCall(t, a, connectRequest{Action: "add", ID: "notes", Folder: path})
	if !strings.Contains(string(encoded(v)), "~/Documents/Course") {
		t.Error(v)
	}
}

func TestFailedRolloverCannotSendTick(t *testing.T) {
	a, _ := fixtureConnect(t)
	next := deskNow().AddDate(0, 0, 1).Format(time.DateOnly)
	if _, err := a.apply([]fields{priority("Read"), tickPick(0, deskToday()), rollTo(next)}); err == nil {
		t.Fatal("expected future day refusal")
	}
	if ids := a.savedTicks("ticks.json"); len(ids) > 0 {
		t.Fatal("stored a tick from a rejected edit")
	}
}

func TestNotionSearchIgnoresNonTitleFields(t *testing.T) {
	a, _ := fixtureConnect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[{"id":"source","title":[{"plain_text":"Study"}],"content":{},"due":"schema","properties":{"Name":{"title":{}}}}]}`)
	}))
	defer srv.Close()
	a.connectors.byID("notion").base = srv.URL
	v := connectCall(t, a, connectRequest{Action: "add", ID: "notion", Secret: "secret"})
	if len(v.Choices) != 1 || v.Choices[0].Name != "Study" {
		t.Fatal(v)
	}
}

func TestCalendarHasNoLocalSwitch(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("calendars")
	c.native = func(kind, action, target string) (nativeResult, error) {
		on := true
		return nativeResult{Enabled: &on, Access: "allowed", Calendars: []connectChoice{{ID: "a", Shared: true}}}, nil
	}
	c.refresh(true)
	if c.cfg.Enabled || !c.snapshot.Load().Enabled {
		t.Fatal("Mac switch was copied into settings")
	}
}

func TestEscapedTokenIsNotTaskText(t *testing.T) {
	a, _ := fixtureConnect(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"results":[{"id":"a","content":"Bearer secret\u0076alue"}]}`)
	}))
	defer srv.Close()
	a.connectors.byID("todoist").base = srv.URL
	v := connectCall(t, a, connectRequest{Action: "add", ID: "todoist", Secret: "secretvalue"})
	if len(v.Items) != 0 {
		t.Fatal("escaped token was displayed")
	}
}

func daysAgo(n int) string { return deskNow().AddDate(0, 0, -n).Format(time.DateOnly) }

func TestCarriedPick(t *testing.T) {
	for _, when := range []string{"today", "before rollover", "after sync", "between rollovers"} {
		t.Run(when, func(t *testing.T) {
			a, _ := fixtureConnect(t)
			edit(t, a, priority("Read"))
			c := a.connectors.byID("reminders")
			c.cfg.Enabled = true
			c.cfg.Picks = []taskPick{{ID: "a", Text: "Read", Day: daysAgo(3)}}
			calls := 0
			c.native = func(_, action, _ string) (nativeResult, error) {
				if action != "complete" {
					t.Fatal(action)
				}
				calls++
				return nativeResult{Access: "allowed"}, nil
			}
			old := []string{tickID(daysAgo(3), 0, "Read")}
			if when == "between rollovers" {
				old[0] = tickID(daysAgo(2), 0, "Read")
			}
			if when == "before rollover" || when == "between rollovers" {
				if err := a.rememberTicks("ticks.json", old); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.deliver(); err != nil {
				t.Fatal(err)
			}
			if when == "today" || when == "after sync" {
				if calls != 0 || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Day != deskToday() {
					t.Fatal(calls, c.cfg.Picks)
				}
				if when == "today" {
					edit(t, a, tickPick(0, deskToday()))
				} else if err := a.rememberTicks("reader-ticks.json", old); err != nil {
					t.Fatal(err)
				}
				if err := c.deliver(); err != nil {
					t.Fatal(err)
				}
			}
			if calls != 1 || len(c.cfg.Picks) != 0 {
				t.Fatal(calls, c.cfg.Picks)
			}
		})
	}
}

func TestEarlierReaderTicks(t *testing.T) {
	for _, rolled := range []bool{false, true} {
		t.Run(fmt.Sprint(rolled), func(t *testing.T) {
			old := daysAgo(14)
			raw := deskFrom(t, map[string]any{"day": old, "tasks": []string{"Read", "Write", "", ""}})
			p := newSyncPair(t, raw, raw)
			p.meet()
			p.mac.connectors = newConnectors(p.mac)
			c := p.mac.connectors.byID("reminders")
			c.cfg.Enabled = true
			c.cfg.Picks = []taskPick{{ID: "a", Day: old, Text: "Read"}}
			calls := 0
			c.native = func(string, string, string) (nativeResult, error) {
				calls++
				return nativeResult{Access: "allowed"}, nil
			}
			edit(t, p.mac, rollTo(deskToday()), priority("Replaced"))
			if err := c.deliver(); err != nil || len(c.cfg.Picks) != 1 {
				t.Fatal(err, c.cfg.Picks)
			}
			edit(t, p.reader, tickPick(0, old))
			if rolled {
				edit(t, p.reader, rollTo(deskToday()))
				if err := p.reader.rememberTicks("ticks.json", []string{tickID(daysAgo(4), 1, "Write")}); err != nil {
					t.Fatal(err)
				}
			}
			p.meet()
			if err := c.deliver(); err != nil || calls != 1 || len(c.cfg.Picks) != 0 {
				t.Fatal(err, calls, c.cfg.Picks)
			}
		})
	}
}

func TestTickHistoryOnUnchangedDesk(t *testing.T) {
	raw := newDesk(deskNow())
	p := newSyncPair(t, raw, raw)
	p.meet()
	p.mac.connectors = newConnectors(p.mac)
	for d := 15; d > 0; d-- {
		var ids []string
		for i := 0; i < 4; i++ {
			ids = append(ids, tickID(daysAgo(d), i, "Read"))
		}
		if err := p.reader.rememberTicks("ticks.json", ids); err != nil {
			t.Fatal(err)
		}
	}
	p.twin.status.set("away")
	p.meet()
	ids := p.mac.savedTicks("reader-ticks.json")
	if len(ids) != 56 || ids[0] != tickID(daysAgo(14), 0, "Read") || ids[55] != tickID(daysAgo(1), 3, "Read") {
		t.Fatal(len(ids))
	}
}

func TestUndoBeforeRetry(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
	if err := c.pick("a"); err != nil {
		t.Fatal(err)
	}
	op := tickPick(0, deskToday())
	edit(t, a, op)
	calls := 0
	c.native = func(string, string, string) (nativeResult, error) { calls++; return nativeResult{}, errConnect }
	if c.deliver() == nil {
		t.Fatal("expected failed completion")
	}
	op["value"] = encoded(false)
	edit(t, a, op)
	if err := c.deliver(); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	picks := newConnectors(a).byID("reminders").cfg.Picks
	if len(picks) != 1 || picks[0].Done || !picks[0].Attempted {
		t.Fatal(picks)
	}
}

func TestTaskNoticeOnce(t *testing.T) {
	for _, how := range []string{"expired", "list", "show", "pick"} {
		t.Run(how, func(t *testing.T) {
			a, _ := fixtureConnect(t)
			c := a.connectors.byID("reminders")
			c.cfg.Enabled = true
			c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(15), Text: "Private"}}
			if how != "expired" {
				c.cfg.Picks[0].Day = deskToday()
				edit(t, a, priority("Private"), tickPick(0, deskToday()))
			}
			c.native = func(string, string, string) (nativeResult, error) {
				if how == "expired" {
					t.Fatal("expired pick sent")
				}
				return nativeResult{Error: "missing"}, errConnect
			}
			if err := c.deliver(); err != nil || len(c.cfg.Picks) != 0 {
				t.Fatal(err, c.cfg.Picks)
			}
			c.publish()
			if how == "pick" {
				c.view.Items = []connectChoice{{ID: "b", Name: "More"}}
				connectCall(t, a, connectRequest{ID: "reminders", Action: "pick", Target: "b"})
			} else if how == "list" {
				w := call(a, "POST", "/v2/connect", a.write, []byte(`{"action":"list"}`))
				if !strings.Contains(w.Body.String(), "no longer there") {
					t.Fatal(w.Body)
				}
			} else {
				v := connectCall(t, a, connectRequest{ID: "reminders", Action: "show"})
				if v.Notice == "" || strings.Contains(v.Notice, "Private") {
					t.Fatal(v.Notice)
				}
			}
			if v := connectCall(t, a, connectRequest{ID: "reminders", Action: "show"}); v.Notice != "" {
				t.Fatal(v.Notice)
			}
		})
	}
}

func TestCalendarPermissionChanges(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("calendars")
	on, access := true, "ask"
	asks := 0
	c.native = func(_, action, _ string) (nativeResult, error) {
		if action == "allow" {
			asks++
			return nativeResult{Access: access}, nil
		}
		if action == "list" && access != "allowed" {
			t.Error("read without permission")
		}
		return nativeResult{Enabled: &on, Access: access, Calendars: []connectChoice{{ID: "a"}}}, nil
	}
	for _, action := range []string{"add", "check"} {
		before := time.Now()
		v := connectCall(t, a, connectRequest{ID: "calendars", Action: action})
		if v.Notice != "Allow access on your Mac, then choose Check now." || c.next.Before(before.Add(10*time.Second)) || c.next.After(time.Now().Add(10*time.Second)) || v.Status == "connected" || len(v.Choices) != 0 {
			t.Error(v, time.Until(c.next))
		}
	}
	access = "allowed"
	c.refresh(true)
	if v := c.snapshot.Load(); v.Notice != "" || v.Status != "connected" || len(v.Choices) != 1 {
		t.Error(v)
	}
	access = "refused"
	c.refresh(true)
	if v := c.snapshot.Load(); !v.Enabled || v.Status != attention || v.Notice != "" || len(v.Choices) != 0 || asks != 1 {
		t.Error(v, asks)
	}
	on = false
	c.refresh(true)
	if v := c.snapshot.Load(); v.Enabled || v.Status != "off" {
		t.Error(v)
	}
}

func TestOneTickOnePick(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(2), Text: "Read"}}
	c.view.Items = []connectChoice{{ID: "b", Name: "Read"}}
	if err := c.pick("b"); err != nil {
		t.Fatal(err)
	}
	var completed []string
	c.native = func(_, action, target string) (nativeResult, error) {
		var ids []string
		if action != "complete" || json.Unmarshal([]byte(target), &ids) != nil || len(ids) != 2 {
			t.Fatal(action, target)
		}
		completed = append(completed, ids[1])
		return nativeResult{Access: "allowed"}, nil
	}
	edit(t, a, tickPick(0, deskToday()))
	if err := c.deliver(); err != nil {
		t.Fatal(err)
	}
	a.connectors = newConnectors(a)
	a.connectors.native = c.native
	c = a.connectors.byID("reminders")
	if err := c.deliver(); err != nil || strings.Join(completed, ",") != "b" || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Day != daysAgo(2) {
		t.Fatal(err, completed, c.cfg.Picks)
	}
	if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(2), 0, "Read")}); err != nil {
		t.Fatal(err)
	}
	if err := c.deliver(); err != nil || strings.Join(completed, ",") != "b,a" || len(c.cfg.Picks) != 0 {
		t.Fatal(err, completed, c.cfg.Picks)
	}
}

func TestPickAgainAfterPlan(t *testing.T) {
	raw := deskFrom(t, map[string]any{"day": daysAgo(1), "tasks": []string{"", "Read", "", ""}})
	a := openDesk(t, filepath.Join(t.TempDir(), "desk"), raw)
	a.connectors = newConnectors(a)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(1), Since: daysAgo(3), Text: "Read", Index: 1}}
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
	// Unfinished work comes along, so the person clears it before picking again.
	edit(t, a, planFor(deskToday(), "Write"), rollTo(deskToday()), setTask(1, "", deskToday()))
	if err := c.pick("a"); err != nil {
		t.Fatal(err)
	}
	if err := c.pick("a"); err == nil || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Since != daysAgo(3) || c.cfg.Picks[0].Day != deskToday() {
		t.Fatal(err, c.cfg.Picks)
	}
	if got := string(noteState(t, a)["tasks"]); got != `["Write","Read","",""]` {
		t.Fatal(got)
	}
	if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(3), 1, "Read")}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	c.native = func(_, action, _ string) (nativeResult, error) {
		calls++
		return nativeResult{Access: "allowed"}, nil
	}
	if err := c.deliver(); err != nil || calls != 1 || len(c.cfg.Picks) != 0 {
		t.Fatal(err, calls, c.cfg.Picks)
	}
}

func TestCalendarUnansweredAtStartup(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("calendars")
	on, asks := true, 0
	c.native = func(_, action, _ string) (nativeResult, error) {
		switch action {
		case "allow":
			asks++
		case "status":
		default:
			t.Fatal(action)
		}
		return nativeResult{Enabled: &on, Access: "ask"}, nil
	}
	c.refresh(true)
	if v := c.snapshot.Load(); !v.Enabled || v.Notice != permissionNotice || asks != 0 {
		t.Fatal(v, asks)
	}
	connectCall(t, a, connectRequest{ID: "calendars", Action: "add"})
	c.refresh(true)
	if asks != 1 {
		t.Fatal(asks)
	}
}

func TestNewPickFromAnotherSource(t *testing.T) {
	for _, name := range []string{"Read", "Write"} {
		a, _ := fixtureConnect(t)
		old := a.connectors.byID("reminders")
		old.cfg.Enabled = true
		old.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(1), Text: "Read"}}
		old.native = func(string, string, string) (nativeResult, error) {
			t.Fatal("a Todoist tick completed a reminder")
			return nativeResult{}, nil
		}
		old.publish()
		c := a.connectors.byID("todoist")
		c.cfg.Enabled = true
		c.view.Items = []connectChoice{{ID: "b", Name: name}}
		if err := c.pick("b"); err != nil {
			t.Fatal(err)
		}
		if name != "Read" {
			edit(t, a, priority("Read"))
		}
		edit(t, a, tickPick(0, deskToday()))
		if err := old.deliver(); err != nil || len(old.cfg.Picks) != 1 || old.cfg.Picks[0].Day != daysAgo(1) {
			t.Fatal(err, old.cfg.Picks)
		}
	}

}

func TestPickAgainWhenSlotCleared(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
	c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(2), Text: "Read"}}
	if err := c.pick("a"); err != nil || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Since != daysAgo(2) {
		t.Fatal(err, c.cfg.Picks)
	}
	edit(t, a, priority("Write"))
	if err := c.pick("a"); err != nil || len(c.cfg.Picks) != 1 || c.cfg.Picks[0].Index != 1 {
		t.Fatal(err, c.cfg.Picks)
	}
}

func TestRepickWhileAnotherTaskOwnsTheSlot(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "a", Day: daysAgo(2), Text: "Read"}}
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}, {ID: "b", Name: "Read"}}
	if err := c.pick("b"); err != nil {
		t.Fatal(err)
	}
	if err := c.pick("a"); err != nil || len(c.cfg.Picks) != 2 || c.cfg.Picks[1].Index != 1 {
		t.Fatal(err, c.cfg.Picks)
	}
}

func TestExistingPicksPreferTodaysOwner(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "b", Day: deskToday(), Text: "Read"}, {ID: "a", Day: daysAgo(2), Text: "Read"}}
	edit(t, a, priority("Read"))
	if err := c.deliver(); err != nil || len(c.cfg.Picks) != 2 || c.cfg.Picks[1].Day != daysAgo(2) {
		t.Fatal(err, c.cfg.Picks)
	}
}

func TestRepickTickOwnership(t *testing.T) {
	for _, tc := range []struct {
		name           string
		slot, tickSlot int
		tickDay        int
		want           int
	}{
		{"another task used the slot", 0, 0, 1, 0},
		{"late tick in original slot", 1, 0, 2, 1},
		{"unrelated tick in new slot", 1, 1, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _ := fixtureConnect(t)
			c := a.connectors.byID("reminders")
			c.cfg.Enabled = true
			c.cfg.Picks = []taskPick{{ID: "a", Text: "Read", Day: daysAgo(2), Waiting: true}}
			c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
			if tc.slot == 1 {
				edit(t, a, priority("Write"))
			}
			if err := c.pick("a"); err != nil {
				t.Fatal(err)
			}
			c = newConnectors(a).byID("reminders")
			calls := 0
			c.native = func(string, string, string) (nativeResult, error) {
				calls++
				return nativeResult{Access: "allowed"}, nil
			}
			if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(tc.tickDay), tc.tickSlot, "Read")}); err != nil {
				t.Fatal(err)
			}
			if err := c.deliver(); err != nil || calls != tc.want || len(c.cfg.Picks) != 1-tc.want {
				t.Fatal(err, calls, c.cfg.Picks)
			}
		})
	}
}

func TestRepickPendingDelivery(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
	if err := c.pick("a"); err != nil {
		t.Fatal(err)
	}
	edit(t, a, tickPick(0, deskToday()))
	c.native = func(string, string, string) (nativeResult, error) { return nativeResult{}, errConnect }
	if c.deliver() == nil {
		t.Fatal("expected failed delivery")
	}
	edit(t, a, priority("Write"))
	if err := c.pick("a"); err == nil || !strings.Contains(err.Error(), "tick") {
		t.Fatal("expected a pending tick notice", err)
	}
	if got := string(noteState(t, a)["tasks"]); got != `["Write","","",""]` {
		t.Fatal(got)
	}
	c = newConnectors(a).byID("reminders")
	if len(c.cfg.Picks) != 1 || !c.cfg.Picks[0].Done || !c.cfg.Picks[0].Attempted {
		t.Fatal(c.cfg.Picks)
	}
	calls := 0
	c.native = func(string, string, string) (nativeResult, error) {
		calls++
		return nativeResult{Access: "allowed"}, nil
	}
	if err := c.deliver(); err != nil || calls != 1 || len(c.cfg.Picks) != 0 {
		t.Fatal(err, calls, c.cfg.Picks)
	}
}

func TestReplacedCarryWaitsForReader(t *testing.T) {
	a, _ := fixtureConnect(t)
	c := a.connectors.byID("reminders")
	c.cfg.Enabled = true
	c.cfg.Picks = []taskPick{{ID: "a", Text: "Read", Day: daysAgo(1)}}
	edit(t, a, priority("Read"))
	if err := c.deliver(); err != nil {
		t.Fatal(err)
	}
	edit(t, a, priority("Write"))
	if err := c.deliver(); err != nil {
		t.Fatal(err)
	}
	c = newConnectors(a).byID("reminders")
	if len(c.cfg.Picks) != 1 || !c.cfg.Picks[0].Waiting {
		t.Fatal("lost carried pick", c.cfg.Picks)
	}
	calls := 0
	c.native = func(string, string, string) (nativeResult, error) {
		calls++
		return nativeResult{Access: "allowed"}, nil
	}
	if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(1), 0, "Read")}); err != nil {
		t.Fatal(err)
	}
	if err := c.deliver(); err != nil || calls != 1 || len(c.cfg.Picks) != 0 {
		t.Fatal(err, calls, c.cfg.Picks)
	}
}

func TestPicksAcrossDays(t *testing.T) {
	a := openDesk(t, filepath.Join(t.TempDir(), "desk"), newDesk(deskNow().AddDate(0, 0, -3)))
	var completed, attempts string
	day := daysAgo(3)
	for _, step := range []struct {
		ago                    int
		pick, tick, fail, want string
	}{
		{3, "a", "", "", ""},
		{2, "b", "b", "b", ""},
		{2, "", "", "", "b"},
		{1, "a", "", "", "b"},
		{0, "a", "", "", "b"},
		{0, "", "a", "a", "b"},
		{0, "", "", "", "ba"},
		{0, "", "", "", "ba"},
	} {
		if next := daysAgo(step.ago); next != day {
			day = next
			// Replay midnight on a historical date, saving the desk's real ticks.
			_, err := a.update(func(raw json.RawMessage) (json.RawMessage, error) {
				state, ticks, ok := prepareEdits(raw, []fields{rollTo(day), setTask(0, "", day)})
				if !ok {
					return nil, errEdit
				}
				return state, a.rememberTicks("ticks.json", ticks)
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		a.connectors = newConnectors(a)
		c := a.connectors.byID("reminders")
		c.cfg.Enabled = true
		c.view.Items = []connectChoice{{ID: "a", Name: "Read"}, {ID: "b", Name: "Read"}}
		c.native = func(_, action, target string) (nativeResult, error) {
			var ids []string
			if action != "complete" || json.Unmarshal([]byte(target), &ids) != nil || len(ids) != 2 {
				t.Fatal(action, target)
			}
			attempts += ids[1]
			if ids[1] == step.fail {
				return nativeResult{}, errConnect
			}
			completed += ids[1]
			return nativeResult{Access: "allowed"}, nil
		}
		if step.pick != "" {
			if step.ago == 0 {
				edit(t, a, priority("Write"))
			}
			if err := c.pickOn(step.pick, day); err != nil {
				t.Fatal(step, err)
			}
		}
		switch step.tick {
		case "b":
			edit(t, a, tickPick(0, day))
		case "a":
			if err := a.rememberTicks("reader-ticks.json", []string{tickID(daysAgo(3), 0, "Read")}); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.deliver(); (err != nil) != (step.fail != "") || completed != step.want {
			t.Fatalf("%+v: %v, completed %q, attempts %q", step, err, completed, attempts)
		}
	}
	if attempts != "bbaa" {
		t.Fatal(attempts)
	}
}

func TestReplacedRepickExpiresFromLastEligibleDay(t *testing.T) {
	for _, age := range []int{14, 15} {
		a, _ := fixtureConnect(t)
		c := a.connectors.byID("reminders")
		c.cfg.Enabled = true
		c.cfg.Picks = []taskPick{{ID: "a", Text: "Read", Day: daysAgo(age)}}
		c.view.Items = []connectChoice{{ID: "a", Name: "Read"}}
		if err := c.pick("a"); err != nil {
			t.Fatal(err)
		}
		edit(t, a, priority("Write"))
		if err := c.deliver(); err != nil || (len(c.cfg.Picks) == 1) != (age == 14) || (c.view.Notice != "") != (age == 15) {
			t.Fatal(age, err, c.cfg.Picks, c.view.Notice)
		}
	}
}
