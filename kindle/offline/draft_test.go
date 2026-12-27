package main

import (
	"bufio"
	"fmt"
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

func TestDraftsSurviveKilledHelper(t *testing.T) {
	const drafts = `{"task0":{"day":"2026-12-23","value":"A"},"task1":{"day":"2026-12-23","value":"B"},"task2":{"day":"2026-12-23","value":"C"},"task3":{"day":"2026-12-23","value":"D"},"plan":{"day":"2026-12-23","notes":"Reflection","tasks":["1","2","3","4"]},"card":{"q":"Why?","a":"Because"},"event":{"when":"2026-12-25","hour":"15:30","title":"Study"},"quote":{"quoteText":"A line","quoteBy":"A name"},"solar":{"sunLatitude":"-12.","sunLongitude":"89.2"}}`
	if dir := os.Getenv("PIXEL_DRAFT_FIXTURE"); dir != "" {
		db, err := store.Create(dir, newDesk(time.Now()))
		if err != nil {
			t.Fatal(err)
		}
		var values fields
		deskDecode([]byte(drafts), &values)
		var ops []fields
		a := newApp(db)
		if _, err := a.drafts.open(dir, a.write); err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		a.drafts.save(w, a.write, "1", encoded(fields{"quote": values["quote"], "solar": values["solar"]}))
		if w.Code != 204 {
			t.Fatal("local checkpoint", w.Code)
		}
		for name, v := range values {
			if name == "quote" || name == "solar" {
				continue
			}
			ops = append(ops, fields{"kind": encoded("SaveDraft"), "name": encoded(name), "value": v})
		}
		body := fmt.Sprintf(`{"id":"0123456789abcdef0123456789abcdef:1","seq":"1","baseRevision":"1","kind":"Commit","args":%s}`, encoded(ops))
		fmt.Println(submit(a, body).Code)
		time.Sleep(10 * time.Second)
		return
	}
	dir := filepath.Join(t.TempDir(), "desk")
	child := exec.Command(os.Args[0], "-test.run=^TestDraftsSurviveKilledHelper$")
	child.Env = append(os.Environ(), "PIXEL_DRAFT_FIXTURE="+dir)
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	line, err := bufio.NewReader(out).ReadString('\n')
	killed := child.Process.Kill()
	child.Wait()
	if err != nil || killed != nil || line != "200\n" {
		t.Fatal("draft save", line, err, killed)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, ok := readRecord(db.View())
	var s fields
	local, err := os.ReadFile(filepath.Join(dir, "pending-drafts.json"))
	if err != nil || !ok || !deskDecode(r.State, &s) || !readableBy6b4d9c7(r.State) {
		t.Fatal("incompatible desk", err)
	}
	all := draftObject(t, s["drafts"])
	for name, v := range draftObject(t, local) {
		all[name] = v
	}
	if !same(encoded(all), []byte(drafts)) || !same(shared(r.State).State, shared(newDesk(time.Now())).State) {
		t.Fatal("missing draft or changed shared desk")
	}
}

func TestFastDraftRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	db, err := store.Create(dir, newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	a.grant = ""
	a.dir = dir
	view := func() fields {
		w := httptest.NewRecorder()
		a.view(w)
		var v fields
		if !deskDecode(w.Body.Bytes(), &v) {
			t.Fatal("view", w.Code)
		}
		return v
	}
	view()
	writer := a.write
	post := func(key, seq, data string) int {
		r := httptest.NewRequest("POST", origin+"/v2/drafts", strings.NewReader(data))
		r.Header.Set("Origin", origin)
		r.Header.Set("X-Pixel", key)
		r.Header.Set("X-Pixel-Draft", seq)
		r.AddCookie(&http.Cookie{Name: "pixel_session", Value: a.cookie})
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		return w.Code
	}
	const latest = `{"card":{"q":"new","a":"writing"}}`
	a.mu.Lock()
	done := make(chan int, 1)
	go func() { done <- post(writer, "2", latest) }()
	select {
	case code := <-done:
		if code != 204 {
			t.Fatal("checkpoint", code)
		}
	case <-time.After(time.Second):
		t.Fatal("checkpoint blocked behind full save")
	}
	a.mu.Unlock()
	if post(writer, "1", "{}") == 204 || post(writer, "3", `{"pairCode":{"password":"123"}}`) == 204 {
		t.Fatal("stale or private input admitted")
	}
	a = newApp(db)
	a.grant = ""
	a.dir = dir
	if !same(view()["pendingDrafts"], []byte(latest)) || post(writer, "4", "{}") == 204 {
		t.Fatal("restart or stale writer")
	}
	if post(a.write, "1", "{}") != 204 || len(view()["pendingDrafts"]) > 4 {
		t.Fatal("resolved draft returned")
	}
}

func TestUnreadableDraftsKeptOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	a := openDesk(t, dir, newDesk(time.Now()))
	path := filepath.Join(dir, "pending-drafts.json")
	for _, raw := range []string{"", "{broken", `{"unknown":{"words":"keep me"}}`, "null", strings.Repeat("x", maxDraftBytes+1)} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		for _, first := range []bool{true, false} {
			w := httptest.NewRecorder()
			a.view(w)
			var view fields
			if w.Code != 200 || !deskDecode(w.Body.Bytes(), &view) || !validDesk(view["state"]) || string(view["pendingDrafts"]) != "null" || (string(view["draftNotice"]) == "true") != first {
				t.Fatalf("open %d first %t: %s", w.Code, first, w.Body.String())
			}
		}
		w := httptest.NewRecorder()
		a.drafts.save(w, a.write, "1", []byte("{}"))
		if w.Code != 204 {
			t.Fatal("could not save new drafts")
		}
		files, _ := filepath.Glob(filepath.Join(dir, "unreadable-drafts-*.json"))
		found := false
		for _, file := range files {
			b, e := os.ReadFile(file)
			if e == nil && string(b) == raw {
				found = true
			}
		}
		if !found {
			t.Fatal("lost original")
		}
	}
}

// 6b4d9c7 used these exhaustive field lists. The other value checks are unchanged.
func readableBy6b4d9c7(raw []byte) bool {
	var s, d fields
	if !validDesk(raw) || !deskDecode(raw, &s) {
		return false
	}
	for k := range s {
		switch k {
		case "tasks", "day", "done", "duration", "left", "count", "history", "journal", "events", "reviews", "extra", "theme", "pet",
			"tomorrow", "end", "rest", "localSelected", "pixelDefaultApplied", "fixed", "face", "format", "rotation", "quote", "quoteStep", "drafts", "sun", "solar", "clockHold", "lastTrustedMs",
			"view", "wallpaper", "wallpapers", "quotePick", "myQuotes", "follow", "followed":
		default:
			return false
		}
	}
	if s["drafts"] != nil && !deskDecode(s["drafts"], &d) {
		return false
	}
	for k := range d {
		switch k {
		case "task0", "task1", "task2", "task3", "plan", "card", "event":
		default:
			return false
		}
	}
	return true
}

func TestAutoDeskDowngrade(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	a := openDesk(t, dir, newDesk(time.Now()))
	edit(t, a, set("awake", "always"))
	if readableBy6b4d9c7(stateOf(t, a)) {
		t.Fatal("fixture accepted Always")
	}
	edit(t, a, set("awake", "auto"))
	if !readableBy6b4d9c7(stateOf(t, a)) {
		t.Error("Auto broke downgrade")
	}
	const pending = `{"quote":{"quoteText":"unfinished","quoteBy":"a"},"solar":{"sunLatitude":"-1.","sunLongitude":"0"}}`
	for name, value := range draftObject(t, []byte(pending)) {
		if _, ok := applyEdits(stateOf(t, a), []fields{{"kind": encoded("SaveDraft"), "name": encoded(name), "value": value}}); ok {
			t.Error("accepted local draft in desk", name)
		}
	}
	s := parts(t, stateOf(t, a))
	s["drafts"] = []byte(pending)
	s["awake"] = encoded("auto")
	a = openDesk(t, filepath.Join(t.TempDir(), "legacy"), encoded(s))
	w := httptest.NewRecorder()
	a.view(w)
	if w.Code != 200 || !same(draftObject(t, w.Body.Bytes())["pendingDrafts"], []byte(pending)) {
		t.Fatal("existing drafts not recovered", w.Code)
	}
	b, err := os.ReadFile(filepath.Join(a.dir, "pending-drafts.json"))
	if err != nil || !same(b, []byte(pending)) || !readableBy6b4d9c7(stateOf(t, a)) {
		t.Fatal("unsafe migration", err)
	}
}

func draftObject(t *testing.T, raw []byte) fields {
	t.Helper()
	var m fields
	if !deskDecode(raw, &m) {
		t.Fatal("invalid object", string(raw))
	}
	return m
}

func TestMigratingDraftKeepsBothVersions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	s := parts(t, newDesk(time.Now()))
	s["drafts"] = []byte(`{"card":{"q":"question","a":"answer"},"quote":{"quoteText":"earlier","quoteBy":"a"}}`)
	a := openDesk(t, dir, encoded(s))
	const later = `{"quote":{"quoteText":"later","quoteBy":"b"}}`
	if err := os.WriteFile(filepath.Join(dir, "pending-drafts.json"), []byte(later), 0600); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.view(w)
	if w.Code != 200 || !same(draftObject(t, w.Body.Bytes())["pendingDrafts"], []byte(later)) {
		t.Fatal("replaced pending draft")
	}
	expect(t, stateOf(t, a), map[string]string{"drafts": `{"card":{"q":"question","a":"answer"}}`})
	copies, _ := filepath.Glob(filepath.Join(dir, "earlier-drafts-*.json"))
	if len(copies) != 1 {
		t.Fatal("missing earlier draft")
	}
	raw, err := os.ReadFile(copies[0])
	if err != nil || !same(raw, []byte(`{"quote":{"quoteText":"earlier","quoteBy":"a"}}`)) {
		t.Fatal("lost earlier draft", err)
	}
}
