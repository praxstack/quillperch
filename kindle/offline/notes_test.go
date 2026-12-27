package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func notesCall(t *testing.T, a *app, action, path string, ok bool) string {
	t.Helper()
	return notesMode(t, a, action, path, ok, false)
}
func notesMode(t *testing.T, a *app, action, path string, ok, intoDaily bool) string {
	t.Helper()
	body := encoded(map[string]any{"action": action, "path": path, "folder": path, "intoDaily": intoDaily})
	w := httptest.NewRecorder()
	a.controlRoutes().ServeHTTP(w, httptest.NewRequest("POST", "/notes", bytes.NewReader(body)))
	if (w.Code == 200) != ok || w.Code == 404 {
		t.Fatal(action, path, w.Code, w.Body.String())
	}
	return w.Body.String()
}
func writeMD(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0640); err != nil {
		t.Fatal(err)
	}
}
func readMD(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
func noteState(t *testing.T, a *app) fields {
	t.Helper()
	r, err := a.current()
	var m fields
	if err != nil || !deskDecode(r.State, &m) {
		t.Fatal(err)
	}
	return m
}
func priority(text string) fields {
	return fields{"kind": encoded("SetPriority"), "day": encoded(deskToday()), "index": encoded(0), "value": encoded(text)}
}
func capturesOf(s fields) map[string]capture {
	var rows []capture
	deskDecode(s["captures"], &rows)
	byID := map[string]capture{}
	for _, row := range rows {
		byID[row.ID] = row
	}
	return byID
}

func captureOp(id, text string) fields {
	return captureWithID(strings.Repeat(id, 32), text)
}
func captureWithID(id, text string) fields {
	at := time.Date(2026, 12, 23, 14, 5, 0, 0, time.Local).UnixMilli()
	return fields{"kind": encoded("AddCapture"), "value": encoded(map[string]any{"id": id, "text": text, "at": at, "done": false})}
}
func TestNotesDaily(t *testing.T) {
	for _, intoDaily := range []bool{false, true} {
		t.Run(fmt.Sprintf("intoDaily=%t", intoDaily), func(t *testing.T) { checkDailyBlock(t, intoDaily) })
	}
}
func checkDailyBlock(t *testing.T, intoDaily bool) {
	a := liveApp(t)
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, ".obsidian"), 0700)
	writeMD(t, filepath.Join(root, ".obsidian/daily-notes.json"), `{"folder":"My 🐈","format":"YYYY/MM/DD [desk]"}`)
	link := filepath.Join(t.TempDir(), "vault")
	if err := os.Symlink(root, link); err != nil {
		t.Fatal(err)
	}
	edit(t, a, priority("Read"), fields{"kind": encoded("SaveNote"), "name": encoded(deskToday()), "value": encoded("One\nTwo")}, fields{"kind": encoded("PlanTomorrow"), "value": encoded(map[string]any{"date": time.Now().AddDate(0, 0, 1).Format(time.DateOnly), "tasks": []string{"Proofs", "", "", ""}})})
	folder := "Pixel"
	if intoDaily {
		folder = "My 🐈"
	}
	path := filepath.Join(root, folder, time.Now().Format("2006/01/02")+" desk.md")
	os.MkdirAll(filepath.Dir(path), 0700)
	prefix := "\ufeffbefore\r\nkeep  \r\n"
	writeMD(t, path, prefix)
	notesMode(t, a, "link", link, true, intoDaily)
	text := readMD(t, path)
	for _, want := range []string{"<!-- pixel:start -->", "- [ ] Read", "0 min", "One\nTwo", "Proofs", "<!-- pixel:end -->"} {
		if strings.Count(text, want) != 1 {
			t.Fatalf("missing %q in %q", want, text)
		}
	}
	suffix := "\r\nOutside  \n"
	writeMD(t, path, strings.Replace(text, "- [ ] Read", "- [x] Study", 1)+suffix)
	notesCall(t, a, "status", "", true)
	tasks, ticks := tasksOf(noteState(t, a))
	if tasks[0] != "Study" || !ticks[0] {
		t.Fatal(tasks, ticks)
	}
	edit(t, a, priority("Local"))
	writeMD(t, path, strings.Replace(readMD(t, path), "Study", "Vault", 1))
	notesCall(t, a, "status", "", true)
	text = readMD(t, path)
	info, _ := os.Stat(path)
	if !strings.HasPrefix(text, prefix) || !strings.HasSuffix(text, suffix) || info.Mode().Perm() != 0640 {
		t.Fatal(text, info.Mode())
	}
	if len(a.keptNames()) != 1 {
		t.Fatal("no conflict copy", text)
	}
	items, err := a.readKept(a.keptNames()[0])
	if err != nil || len(items) != 1 || items[0].Kind != "priority" || !strings.Contains(text+items[0].Text, "Vault") || !strings.Contains(text+items[0].Text, "Local") {
		t.Fatal(items, err, text)
	}
	for _, broken := range []string{text + "<!-- pixel:end -->", text + text, strings.Replace(text, "<!-- pixel:start -->", "", 1), "<!-- pixel:end --><!-- pixel:start -->", strings.Replace(text, "One", "do not discard", 1)} {
		writeMD(t, path, broken)
		if status := notesCall(t, a, "status", "", true); !strings.Contains(status, "problem") || readMD(t, path) != broken {
			t.Fatal(status)
		}
	}
}
func TestNotesPaths(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	os.Chmod(root, 0500)
	defer os.Chmod(root, 0700)
	notesCall(t, a, "link", root, false)
	os.Chmod(root, 0700)
	outside := filepath.Join(t.TempDir(), "out.md")
	writeMD(t, outside, "private")
	os.Symlink(outside, filepath.Join(root, "Escape.md"))
	writeMD(t, filepath.Join(root, ".Cloud.md.icloud"), "")
	writeMD(t, filepath.Join(root, "Big.md"), strings.Repeat("x", 20481))
	notesCall(t, a, "link", root, true)
	for _, s := range []string{"Escape.md", "../out.md", "Big.md", "Cloud.md", ".Cloud.md.icloud"} {
		notesCall(t, a, "pin", s, false)
	}
	for i := 0; i < 9; i++ {
		name := fmt.Sprintf("file %d.md", i)
		writeMD(t, filepath.Join(root, name), strings.Repeat("x", 20480))
		notesCall(t, a, "pin", name, i < 8)
	}
	notesCall(t, a, "unlink", "", true)
	if len(rowsOf(noteState(t, a)["pins"])) != 0 {
		t.Fatal("pins remained")
	}
}
func TestNotesReceiptAndMerge(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	edit(t, p.reader, captureOp("a", "Read"))
	edit(t, p.mac, captureOp("b", "Read"))
	p.meet()
	before, _ := p.mac.current()
	root := t.TempDir()
	notesCall(t, p.mac, "link", root, true)
	path := filepath.Join(root, "Inbox.md")
	// Undo only the desk acknowledgement, as if the process died after rename.
	if _, err := p.mac.update(func(json.RawMessage) (json.RawMessage, error) { return before.State, nil }); err != nil {
		t.Fatal(err)
	}
	p.restartHub()
	notesCall(t, p.mac, "status", "", true)
	if text := readMD(t, path); strings.Count(text, "- [ ] Read (captured 14:05)") != 2 {
		t.Fatal(text)
	}
	edit(t, p.reader, fields{"kind": encoded("DoneCapture"), "name": encoded(strings.Repeat("a", 32))})
	got := p.meet()
	if bytes.Count(got.State, []byte(`"done":true`)) != 2 || bytes.Contains(got.State, []byte(`"sent"`)) {
		t.Fatal(string(got.State))
	}
}
func TestNotesPinnedReview(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	root := t.TempDir()
	path := filepath.Join(root, "Optics.md")
	writeMD(t, path, "# Title\n<script>\nQ:: What?\nA:: Old")
	notesCall(t, p.mac, "link", root, true)
	notesCall(t, p.mac, "pin", "Optics.md", true)
	got := p.meet()
	if !bytes.Contains(got.State, []byte("Title")) || bytes.Contains(got.State, []byte(root)) {
		t.Fatal(string(got.State))
	}
	edit(t, p.reader, fields{"kind": encoded("GradeCard"), "name": encoded("7"), "value": encoded(review{2, 1234567})})
	writeMD(t, path, "Q:: Which?\nA:: New")
	notesCall(t, p.mac, "status", "", true)
	got = p.meet()
	expect(t, got.State, map[string]string{"reviews": `{"7":{"days":2,"due":1234567}}`})
	if rows := rowsOf(noteState(t, p.mac)["extra"]); len(rows) != 1 || !bytes.Contains(rows[0], []byte("Which?")) || !bytes.Contains(rows[0], []byte("New")) {
		t.Fatal(string(got.State))
	}
	notesCall(t, p.mac, "unpin", "Optics.md", true)
	p.meet()
	if len(rowsOf(noteState(t, p.reader)["pins"])) != 0 {
		t.Fatal("stale pin")
	}
}
func oldNotesLink(t *testing.T, p *syncPair) {
	t.Helper()
	p.stopHub()
	server := p.hub.server()
	server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		features := "," + r.Header.Get(featuresHeader) + ","
		for _, key := range []string{"captures", "pins", "cardSources"} {
			if strings.Count(features, ","+key+",") != 1 || strings.Contains(features, ",notes,") {
				t.Errorf("wrong features %s", features)
			}
		}
		if r.Method == "HEAD" && r.URL.Path != "/v2/sync/agenda" {
			t.Error("wrong support check", r.URL.Path)
		}
		r.Header.Del("X-Pixel-Features")
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		rec := httptest.NewRecorder()
		p.hub.ServeHTTP(rec, r)
		for _, wire := range [][]byte{body, rec.Body.Bytes()} {
			for _, key := range []string{"captures", "pins", "cardSources"} {
				if bytes.Contains(wire, []byte(`"`+key+`"`)) {
					t.Errorf("sent %s to an older peer", key)
				}
			}
		}
		rec.Header().Del("X-Pixel-Features")
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	})
	p.address, p.stopHub = serveFixture(t, server, p.address)
	p.twin.link.CloseIdleConnections()
	p.twin.asked = false
}

func TestNotesOlderPeers(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	oldNotesLink(t, p)
	p.meet()
	edit(t, p.reader, captureOp("a", "offline"), set("pet", "owl"))
	edit(t, p.mac, captureOp("b", "Mac"), set("theme", "quiet"))
	p.rounds(1)
	for _, a := range []*app{p.mac, p.reader} {
		m := noteState(t, a)
		if string(m["pet"]) != `"owl"` || string(m["theme"]) != `"quiet"` || len(capturesOf(m)) != 1 {
			t.Fatal(string(encoded(m)))
		}
	}
}

func TestNoteFileRecheck(t *testing.T) {
	root, _ := filepath.EvalSymlinks(t.TempDir())
	vault := markdownFolder(root)
	path := filepath.Join(root, "Read.md")
	writeMD(t, path, "before")
	os.Symlink("Read.md", filepath.Join(root, "alias.md"))
	old, err := vault.read("alias.md", pinLimit)
	if err != nil {
		t.Fatal(err)
	}
	writeMD(t, path, "new words")
	if err = vault.replace(old, "stale"); err != errAgain || readMD(t, path) != "new words" {
		t.Fatal(err)
	}
	fresh, err := vault.read("alias.md", pinLimit)
	if err != nil || vault.replace(fresh, "new words\nmore") != nil || readMD(t, path) != "new words\nmore" {
		t.Fatal(err)
	}
	if _, err = os.Readlink(filepath.Join(root, "alias.md")); err != nil {
		t.Fatal(err)
	}
	writeMD(t, filepath.Join(root, ".Inbox.md.icloud"), "")
	if _, err = vault.read("Inbox.md", pinLimit); err == nil {
		t.Fatal("would shadow a cloud placeholder")
	}
}

func TestCaptureDraftStaysHere(t *testing.T) {
	a := liveApp(t)
	edit(t, a, fields{"kind": encoded("SaveDraft"), "name": encoded("park"), "value": encoded(map[string]string{"text": "unfinished"})})
	r, _ := a.current()
	if !bytes.Contains(r.State, []byte("unfinished")) || bytes.Contains(shared(r.State).State, []byte("unfinished")) {
		t.Fatal(string(r.State))
	}
	for _, bad := range []fields{captureOp("a", ""), captureOp("a", "one\ntwo"), captureOp("b", strings.Repeat("🐈", 141))} {
		if _, err := a.apply([]fields{bad}); err == nil {
			t.Fatal("invalid capture accepted")
		}
	}
}

func TestPinReorderKeepsEachGrade(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	path := filepath.Join(root, "Cards.md")
	writeMD(t, path, "Q:: One\nA:: First\nQ:: Two\nA:: Second")
	notesCall(t, a, "link", root, true)
	notesCall(t, a, "pin", "Cards.md", true)
	edit(t, a, fields{"kind": encoded("GradeCard"), "name": encoded("7"), "value": encoded(review{2, 1234567})})
	writeMD(t, path, "Q:: New\nA:: Inserted\nQ:: Two\nA:: Second\nQ:: One\nA:: Updated")
	notesCall(t, a, "status", "", true)
	m := noteState(t, a)
	cards := rowsOf(m["extra"])
	if len(cards) != 3 || !bytes.Contains(cards[0], []byte("Updated")) || !bytes.Contains(m["reviews"], []byte("1234567")) {
		t.Fatal(string(m["extra"]), string(m["reviews"]))
	}
	writeMD(t, path, "Q:: Two\nA:: Second")
	notesCall(t, a, "status", "", true)
	if !same(m["extra"], noteState(t, a)["extra"]) {
		t.Fatal("removing a pair overwrote a card")
	}
}

func TestFreshMacDoesNotAdoptStalePins(t *testing.T) {
	reader := parts(t, newDesk(time.Now()))
	reader["pins"] = encoded([]pinnedNote{{"Removed.md", "private"}})
	p := newSyncPair(t, newDesk(time.Now()), encoded(reader))
	p.meet()
	if noteState(t, p.mac)["pins"] != nil || noteState(t, p.reader)["pins"] != nil {
		t.Fatal("a reader restored a withdrawn note")
	}
}

func TestNoteFolderBoundaries(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, ".obsidian"), 0700)
	writeMD(t, filepath.Join(root, "Private.md"), "{}")
	os.Symlink("../Private.md", filepath.Join(root, dailySettings))
	notesCall(t, a, "link", root, false)
}

func TestDailyRefusesAmbiguousMarkers(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	path := filepath.Join(root, deskToday()+".md")
	broken := "<!-- pixel: start -->\nwords\n<!-- pixel: end -->"
	writeMD(t, path, broken)
	notesMode(t, a, "link", root, true, true)
	if status := notesCall(t, a, "status", "", true); !strings.Contains(status, "problem") || readMD(t, path) != broken {
		t.Fatal(status)
	}
}

func TestOlderReaderAfterAnUpgrade(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.mac, captureOp("a", "pending"))
	p.meet()
	oldNotesLink(t, p)
	edit(t, p.reader, set("theme", "quiet"))
	p.rounds(1)
	if !bytes.Contains(noteState(t, p.mac)["captures"], []byte("pending")) {
		t.Fatal("lost pending capture")
	}
}

func TestUnlinkAfterInterruptedRefresh(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	writeMD(t, filepath.Join(root, "Card.md"), "pinned")
	notesCall(t, a, "link", root, true)
	notesCall(t, a, "pin", "Card.md", true)
	writeMD(t, filepath.Join(a.dir, "notes.json"), "{}")
	notesCall(t, a, "status", "", true)
	if noteState(t, a)["pins"] != nil {
		t.Fatal("preview was still shared after unlink")
	}
}

func TestPinAndReviewAcrossOldPeerUpgrade(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	oldNotesLink(t, p)
	p.meet()
	root := t.TempDir()
	writeMD(t, filepath.Join(root, "Card.md"), "Q:: One\nA:: First")
	notesCall(t, p.mac, "link", root, true)
	notesCall(t, p.mac, "pin", "Card.md", true)
	p.rounds(2)
	edit(t, p.reader, fields{"kind": encoded("GradeCard"), "name": encoded("7"), "value": encoded(review{2, 1234567})})
	p.restartHub()
	p.restartTwin()
	got := p.meet()
	expect(t, got.State, map[string]string{"extra": `[["Card","One","First"]]`, "reviews": `{"7":{"days":2,"due":1234567}}`})
}

func TestNoPinCanOverwritePersonalCard(t *testing.T) {
	a := liveApp(t)
	root := t.TempDir()
	path := filepath.Join(root, "Card.md")
	writeMD(t, path, "Q:: One\nA:: First")
	notesCall(t, a, "link", root, true)
	notesCall(t, a, "pin", "Card.md", true)
	r, _ := a.current()
	h := withheld{omit: []string{"pins", "cardSources", "captures"}}
	var next fields
	deskDecode(h.outgoing(r.State), &next)
	next["extra"] = encoded([][]string{{"My revision", "Mine", "Keep me"}, {"Card", "One", "First"}})
	got := h.restore(r.State, merged{State: encoded(next), Edits: at(1)}, at(2), at(1))
	if _, err := a.update(func(json.RawMessage) (json.RawMessage, error) { return got.State, nil }); err != nil {
		t.Fatal(err)
	}
	writeMD(t, path, "Q:: One\nA:: Changed")
	notesCall(t, a, "status", "", true)
	expect(t, stateOf(t, a), map[string]string{"extra": `[["My revision","Mine","Keep me"],["Card","One","Changed"]]`})
}

func TestCaptureDeletionSurvivesRollback(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, captureOp("c", "My words"))
	before := stateOf(t, a)
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Inbox.md")
	if !strings.Contains(readMD(t, path), "My words") {
		t.Fatal("missing capture")
	}
	if !capturesOf(noteState(t, a))[strings.Repeat("c", 32)].Done {
		t.Error("not ticked")
	}
	writeMD(t, path, "Kept\n")
	if _, err := a.update(func(json.RawMessage) (json.RawMessage, error) { return before, nil }); err != nil {
		t.Fatal(err)
	}
	notesCall(t, a, "status", "", true)
	if got := readMD(t, path); got != "Kept\n" {
		t.Error(got)
	}
	if !capturesOf(noteState(t, a))[strings.Repeat("c", 32)].Done {
		t.Error("missing acknowledgement")
	}
}

func TestInboxCaptureCapacity(t *testing.T) {
	a := liveApp(t)
	var ops []fields
	for i := 0; i < 100; i++ {
		id := fmt.Sprintf("%032x", 100-i)
		ops = append(ops, fields{"kind": encoded("AddCapture"), "value": encoded(map[string]any{"id": id, "at": time.Now().UnixMilli() + int64(i), "text": fmt.Sprint(i), "done": false})})
	}
	edit(t, a, ops[:1]...)
	edit(t, a, ops[1:50]...)
	edit(t, a, ops[50:]...)
	next := captureOp("a", "new")
	if _, err := a.apply([]fields{next}); err == nil {
		t.Fatal("replaced an open capture")
	}
	for _, i := range []int{95, 99} {
		edit(t, a, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", i))})
	}
	edit(t, a, next)
	rows := capturesOf(noteState(t, a))
	if len(rows) != 100 || rows[fmt.Sprintf("%032x", 99)].Text != "" || !rows[fmt.Sprintf("%032x", 95)].Done || rows[fmt.Sprintf("%032x", 100)].Text != "0" {
		t.Fatal("wrong capture removed")
	}
}

func TestCaptureUpgradeAndRollback(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	oldNotesLink(t, p)
	p.meet()
	for i, id := range []string{"a", "b"} {
		if i == 1 {
			oldNotesLink(t, p)
		}
		edit(t, p.reader, captureOp(id, "reader "+id), set("pet", []string{"owl", "cat"}[i]))
		edit(t, p.mac, captureOp([]string{"c", "d"}[i], "mac "+id), set("theme", []string{"quiet", "press"}[i]))
		p.rounds(1)
		p.restartTwin()
		p.rounds(1)
		for _, a := range []*app{p.reader, p.mac} {
			m := noteState(t, a)
			if len(capturesOf(m)) != 2*i+1 || !deskEnum(m["pet"], []string{"owl", "cat"}[i]) || !deskEnum(m["theme"], []string{"quiet", "press"}[i]) {
				t.Fatal(string(encoded(m)))
			}
		}
		p.restartHub()
		got := p.meet()
		if len(capturesOf(parts(t, got.State))) != 2*i+2 {
			t.Fatal(string(got.State))
		}
		for _, key := range []string{"reader ", "mac "} {
			if !bytes.Contains(got.State, []byte(key+id)) {
				t.Fatal(string(got.State))
			}
		}
	}
}

func TestOwnedNoteStaysSeparate(t *testing.T) {
	for _, alias := range []bool{false, true} {
		a, root := liveApp(t), t.TempDir()
		os.Mkdir(filepath.Join(root, ".obsidian"), 0700)
		writeMD(t, filepath.Join(root, dailySettings), `{"folder":"Journal"}`)
		os.Mkdir(filepath.Join(root, "Journal"), 0700)
		daily := filepath.Join(root, "Journal", deskToday()+".md")
		writeMD(t, daily, "Private")
		if alias {
			if err := os.Symlink("Journal", filepath.Join(root, "Pixel")); err != nil {
				t.Fatal(err)
			}
		}
		_, err := a.notes(noteRequest{Action: "link", Folder: root})
		if readMD(t, daily) != "Private" {
			t.Error("wrote the person's daily note")
		}
		if !alias && err == nil {
			path := filepath.Join(root, "Pixel", deskToday()+".md")
			writeMD(t, path, strings.Replace(readMD(t, path), "- [ ] ", "- [x] Owned", 1))
			notesCall(t, a, "status", "", true)
			tasks, done := tasksOf(noteState(t, a))
			if tasks[0] != "Owned" || !done[0] {
				t.Fatal(tasks, done)
			}
		} else if !alias {
			t.Fatal(err)
		}
	}
}

func TestSplitFullCaptureLists(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	root := t.TempDir()
	writeMD(t, filepath.Join(root, "Study.md"), "Q:: Light?\nA:: Waves")
	notesCall(t, p.mac, "link", root, true)
	notesCall(t, p.mac, "pin", "Study.md", true)
	for side, a := range []*app{p.mac, p.reader} {
		var ops []fields
		for i := 0; i < 51; i++ {
			id := fmt.Sprintf("%032x", side*51+i)
			ops = append(ops, captureWithID(id, id))
		}
		edit(t, a, ops...)
	}
	edit(t, p.mac, set("pet", "owl"))
	edit(t, p.reader, set("theme", "quiet"))
	p.twin.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		resp, err := p.twin.link.RoundTrip(r)
		if err == nil && r.URL.Path == "/v2/sync" {
			raw, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if readErr != nil || !bytes.Contains(raw, []byte(`"capturesFull":true`)) || bytes.Contains(raw, []byte(`"captures":`)) {
				t.Error("full reply must omit both the list and its edit time", readErr)
			}
			resp.Body = io.NopCloser(bytes.NewReader(raw))
		}
		return resp, err
	})
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.twin.client.Transport = p.twin.link
	for _, a := range []*app{p.mac, p.reader} {
		m := noteState(t, a)
		if len(rowsOf(m["pins"])) != 1 || cardKeys(m)[0] == "" {
			t.Fatal("full thought lists blocked pins or card sources")
		}
		expect(t, stateOf(t, a), map[string]string{"pet": `"owl"`, "theme": `"quiet"`})
		if !a.capturesFull.Load() || len(capturesOf(noteState(t, a))) != 51 {
			t.Fatal("lost a capture")
		}
	}
	for _, i := range []int{0, 1} {
		edit(t, p.mac, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", i))})
	}
	got := p.meet()
	if len(capturesOf(parts(t, got.State))) != 100 {
		t.Fatal("wrong size")
	}
}

func TestInboxRenameAndRecovery(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	path := filepath.Join(root, "Inbox.md")
	id := strings.Repeat("a", 32)
	// A prior process replaced the inbox but stopped before writing its ledger.
	old := "Keep\n- [x] Edited\n<!-- pixel:capture:" + id + " -->\n"
	writeMD(t, path, old)
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	edit(t, a, captureOp("a", "Original"), captureOp("b", "New"))
	notesCall(t, a, "link", root, true)
	after, err := os.Stat(path)
	if err != nil || os.SameFile(before, after) {
		t.Fatal("expected a replacement", err)
	}
	text := readMD(t, path)
	if !strings.HasPrefix(text, old) || strings.Contains(text, "Original") || strings.Count(text, "New") != 1 {
		t.Fatal(text)
	}
	for _, row := range capturesOf(noteState(t, a)) {
		if !row.Done {
			t.Fatal("not acknowledged", row)
		}
	}
}

func TestSameCaptureIDKeepsBothWords(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	edit(t, p.mac, captureOp("a", "Mac text"))
	edit(t, p.reader, captureOp("a", "Reader text"))
	got := p.meet()
	if bytes.Count(got.State, []byte("Mac text")) != 1 || bytes.Count(got.State, []byte("Reader text")) != 1 {
		t.Fatal(string(got.State))
	}
}

func TestReconnectedHubLacksNotes(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.reader, captureOp("a", "My note"))
	p.meet()
	oldNotesLink(t, p)
	// A closed idle connection need not cause an HTTP error before redial.
	p.twin.asked = true
	edit(t, p.reader, set("pet", "owl"), captureOp("b", "My second note"))
	p.rounds(2)
	expect(t, stateOf(t, p.mac), map[string]string{"pet": `"owl"`})
	p.restartHub()
	if got := p.meet(); len(capturesOf(parts(t, got.State))) != 2 {
		t.Fatal(string(got.State))
	}
}

func TestMissingFieldCannotRetirePendingCaptures(t *testing.T) {
	a := liveApp(t)
	edit(t, a, captureOp("a", "Keep this"))
	mine := stateOf(t, a)
	other := parts(t, mine)
	delete(other, "captures")
	other["pet"] = encoded("owl")
	got := mergeMeeting(mine, mine, encoded(other), edits{}, edits{}, false)
	if !bytes.Contains(got.State, []byte("Keep this")) {
		t.Fatal(string(got.State))
	}
}

func TestReconnectWithUntimedCaptures(t *testing.T) {
	a := liveApp(t)
	edit(t, a, captureOp("a", "Saved before pairing"))
	p := newSyncPair(t, newDesk(time.Now()), stateOf(t, a))
	p.meet()
	oldNotesLink(t, p)
	p.twin.asked = true
	p.twin.s.log.Edits = edits{Ms: map[string]int64{"": 0}}
	edit(t, p.reader, set("pet", "owl"))
	p.rounds(1)
	expect(t, stateOf(t, p.mac), map[string]string{"pet": `"owl"`})
}

func TestDeliveryWaitsForWritableInbox(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	path := filepath.Join(root, "Inbox.md")
	writeMD(t, path, "Keep these words.")
	if err := os.Chmod(path, 0400); err != nil {
		t.Fatal(err)
	}
	var ops []fields
	for i := 0; i < 100; i++ {
		ops = append(ops, captureWithID(fmt.Sprintf("%032x", i), fmt.Sprintf("Item %d", i)))
	}
	edit(t, a, ops[:50]...)
	edit(t, a, ops[50:]...)
	if status := notesCall(t, a, "link", root, true); !strings.Contains(status, "problem") || readMD(t, path) != "Keep these words." {
		t.Fatal(status)
	}
	for _, row := range capturesOf(noteState(t, a)) {
		if row.Done {
			t.Fatal("ticked before delivery")
		}
	}
	if err := os.Chmod(path, 0600); err != nil {
		t.Fatal(err)
	}
	notesCall(t, a, "status", "", true)
	notesCall(t, a, "status", "", true)
	text := readMD(t, path)
	if !strings.HasPrefix(text, "Keep these words.\n") || strings.Count(text, "<!-- pixel:capture:") != 100 {
		t.Fatal("incomplete or repeated delivery")
	}
	for id, row := range capturesOf(noteState(t, a)) {
		if !row.Done || strings.Count(text, id) != 1 {
			t.Fatal(id, row)
		}
	}
}

func TestDailyTickBelongsToItsText(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, priority("Read"))
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	edit(t, a, priority("Write"))
	writeMD(t, path, strings.Replace(readMD(t, path), "[ ] Read", "[x] Read", 1))
	notesCall(t, a, "status", "", true)
	tasks, ticks := tasksOf(noteState(t, a))
	if tasks[0] != "Write" || ticks[0] || !strings.Contains(readMD(t, path), "[ ] Write") {
		t.Fatal(tasks, ticks)
	}
}

func TestDailyUnknownBase(t *testing.T) {
	for _, change := range []string{"relink", "format", "mode"} {
		t.Run(change, func(t *testing.T) {
			a, root := liveApp(t), t.TempDir()
			q := noteRequest{Action: "link", Folder: root}
			edit(t, a, priority("Desk"))
			notesCall(t, a, "link", root, true)
			path := filepath.Join(root, "Pixel", deskToday()+".md")
			text := strings.Replace(readMD(t, path), "[ ] Desk", "[x] File", 1)
			switch change {
			case "relink":
				notesCall(t, a, "unlink", "", true)
			case "format":
				q.Daily = "YYYYMMDD"
				path = filepath.Join(root, "Pixel", dailyName(q.Daily, deskNow()))
			case "mode":
				q.IntoDaily = true
				path = filepath.Join(root, deskToday()+".md")
			}
			writeMD(t, path, text)
			status, err := a.notes(q)
			tasks, ticks := tasksOf(noteState(t, a))
			if err != nil || status["problem"] != nil || tasks[0] != "Desk" || ticks[0] || !strings.Contains(readMD(t, path), "[ ] Desk") {
				t.Fatal(status, err, tasks, ticks)
			}
			names := a.keptNames()
			if len(names) != 1 {
				t.Fatal(names)
			}
			items, err := a.readKept(names[0])
			if err != nil || len(items) != 1 || items[0] != (leftover{Kind: "priority", Day: deskToday(), Text: "File"}) {
				t.Fatal(items, err)
			}
		})
	}
}

func TestDailyStaleBlock(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, priority("Today"))
	notesCall(t, a, "link", root, true)
	config := filepath.Join(a.dir, "notes.json")
	var link noteLink
	if !deskDecode([]byte(readMD(t, config)), &link) {
		t.Fatal("missing link")
	}
	link.Base.Day = deskNow().AddDate(0, 0, -1).Format(time.DateOnly)
	writeMD(t, config, string(encoded(link)))
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	text := strings.Replace(readMD(t, path), deskToday(), link.Base.Day, 1)
	text = strings.Replace(text, "[ ] Today", "[x] Yesterday", 1)
	writeMD(t, path, text)
	notesCall(t, a, "status", "", true)
	tasks, ticks := tasksOf(noteState(t, a))
	if tasks[0] != "Today" || ticks[0] || readMD(t, path) != text {
		t.Fatal(tasks, ticks)
	}
}

func TestDailyTokens(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	for _, token := range []string{"gggg", "ww", "DDDD", "DDD", "GGGG", "WW", "Qo", "YYYYY", "mm", "HH", "wo", "W"} {
		_, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: "Journal/YYYY-" + token + "-DD"})
		if err == nil || !strings.Contains(err.Error(), token) {
			t.Errorf("%s: %v", token, err)
		}
	}
	for _, token := range []string{"GGGGWW", "LT", "DDDD", "gggg", "ww"} {
		_, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: token + "/YYYY-MM-DD"})
		if err == nil || !strings.Contains(err.Error(), token) {
			t.Errorf("folder %s: %v", token, err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, ".obsidian"), 0700); err != nil {
		t.Fatal(err)
	}
	writeMD(t, filepath.Join(root, dailySettings), `{"format":"YYYY-DDDD"}`)
	notesCall(t, a, "link", root, false)
	format := "Day/YYYYMMDD [gggg ww DDDD] Do d dd ddd dddd"
	if _, err := a.notes(noteRequest{Action: "link", Folder: root, Daily: format}); err != nil {
		t.Fatal(err)
	}
	if got := dailyName(format, time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)); got != "Day/20261223 gggg ww DDDD 23rd 3 We Wed Wednesday.md" {
		t.Fatal(got)
	}
}

func TestDailyWaitForExistingNote(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, captureOp("a", "Inbox still works"))
	notesMode(t, a, "link", root, true, true)
	notesCall(t, a, "status", "", true)
	path := filepath.Join(root, deskToday()+".md")
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("created a personal note", err)
	}
	if !strings.Contains(readMD(t, filepath.Join(root, "Inbox.md")), "Inbox still works") {
		t.Fatal("inbox stalled")
	}
	writeMD(t, path, "My template\n")
	notesCall(t, a, "status", "", true)
	if !strings.HasPrefix(readMD(t, path), "My template\n"+blockStart) {
		t.Fatal("missing block")
	}
}

func TestDailyReflectionCRLF(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	edit(t, a, fields{"kind": encoded("SaveNote"), "name": encoded(deskToday()), "value": encoded("One\r\nTwo")})
	notesCall(t, a, "link", root, true)
	path := filepath.Join(root, "Pixel", deskToday()+".md")
	if status := notesCall(t, a, "status", "", true); strings.Contains(status, "problem") || !strings.Contains(readMD(t, path), "One\nTwo") {
		t.Fatal(status)
	}
}

func TestDeliveredThoughtCannotReopen(t *testing.T) {
	a := liveApp(t)
	edit(t, a, captureOp("a", "Keep"))
	notesCall(t, a, "link", t.TempDir(), true)
	id := strings.Repeat("a", 32)
	if _, err := a.apply([]fields{{"kind": encoded("DoneCapture"), "name": encoded(id), "value": encoded(false)}}); err == nil || !capturesOf(noteState(t, a))[id].Done {
		t.Fatal("reopened a delivered thought")
	}
}

func TestNotesProblemInMacStatus(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	notesCall(t, a, "link", root, true)
	check := func(want bool) {
		t.Helper()
		status, err := a.notes(noteRequest{Action: "status"})
		if err != nil || (status["problem"] != nil) != want {
			t.Fatal(status, err)
		}
		for _, path := range []string{"/v2/peer", "/v2/changes"} {
			w := call(a, "POST", path, a.write, []byte("0"))
			var reply map[string]any
			if w.Code != 200 || !deskDecode(w.Body.Bytes(), &reply) || reply["notesProblem"] != status["problem"] {
				t.Errorf("%s %v, notes %v", path, reply, status)
			}
		}
	}
	if err := os.Chmod(root, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(root, 0700)
	check(true)
	os.Chmod(root, 0700)
	check(false)
	inbox := filepath.Join(root, "Inbox.md")
	writeMD(t, inbox, "Keep")
	os.Chmod(inbox, 0400)
	edit(t, a, captureOp("a", "Pending"))
	check(true)
	os.Chmod(inbox, 0600)
	check(false)
	if err := os.Rename(root, root+".away"); err != nil {
		t.Fatal(err)
	}
	defer os.Rename(root+".away", root)
	check(true)
	notesCall(t, a, "unlink", "", true)
	check(false)
}

func TestInboxWarningWithoutSwap(t *testing.T) {
	for _, intoDaily := range []bool{false, true} {
		warning := noteWarning(intoDaily, false)
		if !strings.Contains(warning, "another app saves your inbox") || strings.Contains(warning, "daily note") != intoDaily {
			t.Fatal(warning)
		}
	}
	if noteWarning(false, true) != "" {
		t.Fatal("unexpected warning")
	}
}

func TestInboxCrashBeforeReceiptAndTick(t *testing.T) {
	a, root := liveApp(t), t.TempDir()
	v, err := openFolder(root)
	if err != nil {
		t.Fatal(err)
	}
	edit(t, a, captureOp("a", "Read"), captureOp("b", "Write"))
	var rows []capture
	if !deskDecode(noteState(t, a)["captures"], &rows) || len(rows) != 2 {
		t.Fatal("missing list")
	}
	if err := writeInbox(v, "Inbox.md", rows); err != nil {
		t.Fatal(err)
	}
	before := readMD(t, filepath.Join(root, "Inbox.md"))
	if err := a.deliverCaptures(v, "Inbox.md"); err != nil {
		t.Fatal(err)
	}
	if readMD(t, filepath.Join(root, "Inbox.md")) != before || strings.Count(before, "(captured ") != 2 {
		t.Fatal("repeated delivery")
	}
	if !deskDecode(noteState(t, a)["captures"], &rows) || len(rows) != 2 || !rows[0].Done || !rows[1].Done {
		t.Fatal("not ticked after restart")
	}
}

func TestCardSourceMovesInMergeWithOlderReader(t *testing.T) {
	base := parts(t, newDesk(mergeDay))
	base["extra"] = encoded([][]string{{"Card", "Question", "Answer"}})
	reader := parts(t, encoded(base))
	reader["extra"] = encoded([][]string{{"Mine", "Keep", "Me"}, {"Card", "Question", "Answer"}})
	id := strings.Repeat("a", 32)
	mac := parts(t, encoded(base))
	mac["cardSources"] = encoded(map[string]int{id: 0})
	for _, features := range []string{"", "cardSources"} {
		var h withheld
		h.limit(features, nil)
		own := h.outgoing(encoded(mac))
		got := h.restore(encoded(mac), mergeMeeting(encoded(base), own, encoded(reader), at(1), at(2), false), at(1), at(2))
		expect(t, got.State, map[string]string{"extra": string(reader["extra"]), "cardSources": string(encoded(map[string]int{id: 1}))})
	}
}

func TestInboxCollisionAfterDelivery(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	root := t.TempDir()
	edit(t, p.mac, captureOp("a", "Zebra"))
	notesCall(t, p.mac, "link", root, true)
	edit(t, p.reader, captureOp("a", "Apple"))
	p.lose()
	p.meet()
	notesCall(t, p.mac, "status", "", true)
	text := readMD(t, filepath.Join(root, "Inbox.md"))
	if strings.Count(text, "Zebra") != 1 || strings.Count(text, "Apple") != 1 {
		t.Fatal(text)
	}
	var rows []capture
	if !deskDecode(parts(t, p.meet().State)["captures"], &rows) || len(rows) != 2 || !rows[0].Done || !rows[1].Done {
		t.Fatal(rows)
	}
}
