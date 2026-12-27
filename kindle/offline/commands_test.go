package main

import (
	"bytes"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

func example(seq, rev int, pet string) string {
	return fmt.Sprintf(`{"id":"0123456789abcdef0123456789abcdef:%d","seq":"%d","baseRevision":"%d","kind":"Commit","args":[{"kind":"SetPreference","name":"pet","value":"%s"}]}`, seq, seq, rev, pet)
}

func submit(a *app, body string) *httptest.ResponseRecorder {
	r := httptest.NewRecorder()
	a.command(r, []byte(body))
	return r
}

func TestReceiptsAcrossRestart(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	db, err := store.Create(dir, newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	var replies []string
	for n := 1; n <= 65; n++ {
		// A deliberate no-op still consumes a sequence, but not a content revision.
		w := submit(a, example(n, min(2, n), "owl"))
		if w.Code != 200 {
			t.Fatal(n, w.Code)
		}
		replies = append(replies, w.Body.String())
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	a = newApp(db)
	if submit(a, example(1, 1, "owl")).Code != 409 {
		t.Fatal("evicted replay")
	}
	for n := 2; n <= 65; n++ {
		w := submit(a, example(n, 2, "owl"))
		if w.Code != 200 || w.Body.String() != replies[n-1] {
			t.Fatal("lost receipt", n, w.Code)
		}
	}
	for _, body := range []string{example(65, 2, "cat"), example(65, 2, "owl") + " ", example(67, 2, "cat"), example(66, 1, "cat")} {
		if submit(a, body).Code != 409 {
			t.Fatal("conflict accepted")
		}
	}
	if db.View().Generation != 66 {
		t.Fatal("replay mutated disk")
	}
	path := filepath.Join(filepath.Dir(dir), "copy.json")
	if err = exportDesk(dir, path, time.Now()); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte("0123456789abcdef")) || bytes.Contains(data, []byte("receipts")) {
		t.Fatal("private metadata exported")
	}
	p, raw, err := inspectDesk(path)
	if err != nil || !bytes.Contains(raw, []byte(`"pet":"owl"`)) {
		t.Fatal("export lost edit")
	}
	restored := filepath.Join(filepath.Dir(dir), "copy")
	if restoreDesk(path, restored, p.Digest) != nil {
		t.Fatal("restore failed")
	}
	copyDB, err := store.Open(restored)
	if err != nil || submit(newApp(copyDB), example(1, 1, "rabbit")).Code != 200 {
		t.Fatal("new lineage inherited receipts")
	}
}

func TestInvalidCommands(t *testing.T) {
	db, err := store.Create(filepath.Join(t.TempDir(), "desk"), newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	good := example(1, 1, "owl")
	for _, pair := range [][2]string{
		{`"pet"`, `"history"`}, {`"owl"`, `"horse"`}, {`"seq":"1"`, `"seq":"01"`},
		{`"seq":"1"`, `"seq":"1","seq":"1"`}, {`"seq":"1"`, `"SEQ":"1"`},
		{`"Commit"`, `"patch"`}, {`"SetPreference"`, `"SetDone"`}, {`"owl"`, `"owl","path":"/"`},
		{`"args":`, `"file":1,"args":`}, {`"owl"}`, `"owl"},{"kind":"Unknown"}`},
	} {
		if submit(a, strings.Replace(good, pair[0], pair[1], 1)).Code != 422 {
			t.Fatal(pair)
		}
	}
	if db.View().Generation != 1 {
		t.Fatal("partial write")
	}
}

func TestReceiptValidationAndLaterChanges(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "desk")
	db, err := store.Create(dir, newDesk(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	old := example(1, 1, "rabbit")
	original := submit(a, old)
	if original.Code != 200 || submit(a, example(2, 2, "owl")).Code != 200 {
		t.Fatal("edits failed")
	}
	v := db.View()
	r, ok := readRecord(v)
	if !ok || r.Revision != 3 || r.Sequence != 2 || !bytes.Contains(r.State, []byte(`"pet":"owl"`)) {
		t.Fatal("revision")
	}
	if response := submit(a, old); response.Code != 200 || response.Body.String() != original.Body.String() || !bytes.Equal(db.View().Payload, v.Payload) {
		t.Fatal("reverted newer edit")
	}
	for _, change := range []func(*record){
		func(x *record) { x.Protocol++ },
		func(x *record) { x.Sequence++ },
		func(x *record) { x.Revision = 1 },
		func(x *record) { x.Receipts[0].Receipt.Generation++ },
		func(x *record) { x.Receipts[1].Receipt.ID = x.Receipts[0].Receipt.ID },
		func(x *record) { x.Receipts[0].Digest = "truncated" },
		func(x *record) { x.Receipts = x.Receipts[1:] },
		func(x *record) { x.State = encoded(map[string]int{"unknown": 1}) },
	} {
		copy, _ := readRecord(v)
		change(&copy)
		if _, ok := readRecord(store.Snapshot{Generation: v.Generation, Payload: encoded(copy)}); ok {
			t.Fatal("corrupt ledger accepted")
		}
	}
}

func TestAtomicEditsAndCredit(t *testing.T) {
	raw := newDesk(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	apply := func(data []byte, body string, want bool) []byte {
		t.Helper()
		var ops []fields
		if !deskDecode([]byte(body), &ops) {
			t.Fatal("fixture")
		}
		result, ok := applyEdits(data, ops)
		if ok != want {
			t.Fatal(body, ok)
		}
		return result
	}
	for _, v := range []string{"null", "[0]", "[901,0]", "[0,-1801]", "[0,1.5]", "[null,0]", "[0,1,2]"} {
		apply(raw, `[{"kind":"SetPreference","name":"solar","value":`+v+`}]`, false)
	}
	located := apply(raw, `[{"kind":"SetPreference","name":"solar","value":[-900,1800]}]`, true)
	cleared := apply(located, `[{"kind":"SetPreference","name":"solar","value":[]}]`, true)
	if !bytes.Equal(canonicalState(raw), canonicalState(cleared)) {
		t.Fatal("daylight removal changed unrelated preferences")
	}
	draft := apply(raw, `[{"kind":"SaveDraft","name":"task0","value":{"day":"2026-01-01","value":"One"}}]`, true)
	apply(draft, `[{"kind":"DiscardDraft","name":"task0"},{"kind":"SetPriority","index":0,"value":"New","day":"2026-01-02"}]`, false)
	if !bytes.Contains(draft, []byte("task0")) {
		t.Fatal("draft deleted on conflict")
	}
	updated := apply(draft, `[{"kind":"SetPriority","index":0,"value":"New","day":"2026-01-01"},{"kind":"DiscardDraft","name":"task0"}]`, true)
	if bytes.Contains(updated, []byte("task0")) {
		t.Fatal("committed draft still present")
	}
	running := apply(updated, `[{"kind":"SampleClock","value":1767225600000},{"kind":"Start","duration":25,"end":1767227100000,"left":1500,"rest":false,"localSelected":true,"day":""}]`, true)
	finish := `{"kind":"Finish","duration":25,"end":0,"left":0,"rest":false,"localSelected":false,"day":"2026-01-01"}`
	apply(running, "["+finish+"]", false)
	ended := apply(running, `[{"kind":"SampleClock","value":1767227100000},`+finish+"]", true)
	apply(ended, "["+finish+"]", false)
	if !bytes.Contains(ended, []byte(`"history":{"2026-01-01":25}`)) || !bytes.Contains(ended, []byte(`"count":1`)) {
		t.Fatal("missing credit")
	}
}

func TestEventIdentityUpgrade(t *testing.T) {
	const entry = `{"time":"2026-02-28T16:30","title":"Study"}`
	raw := bytes.Replace(newDesk(time.Now()), []byte(`"events":[]`), []byte(`"events":[`+entry+","+entry+`]`), 1)
	if !validDesk(raw) {
		t.Fatal("legacy input")
	}
	db, err := store.Create(filepath.Join(t.TempDir(), "desk"), raw)
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	const migrate = `{"kind":"IdentifyEvents"}`
	const remove = `{"kind":"RemoveEvent","index":0,"value":{"time":"2026-02-28T16:30","title":"Study","id":"legacy-0"}}`
	request := func(ops string) string {
		return strings.Replace(example(1, 1, "owl"), `{"kind":"SetPreference","name":"pet","value":"owl"}`, ops, 1)
	}
	for _, ops := range []string{migrate, remove, migrate + "," + strings.Replace(remove, "legacy-0", "legacy-1", 1)} {
		if submit(a, request(ops)).Code != 422 || !bytes.Equal(db.View().Payload, raw) {
			t.Fatal("partial migration or wrong duplicate removed")
		}
	}
	body := request(migrate + "," + remove)
	first := submit(a, body)
	retry := submit(a, body)
	if first.Code != 200 || retry.Code != 200 || first.Body.String() != retry.Body.String() || db.View().Generation != 2 {
		t.Fatal("migration replay")
	}
	r, ok := readRecord(db.View())
	if !ok || bytes.Contains(r.State, []byte("legacy-0")) || !bytes.Contains(r.State, []byte("legacy-1")) {
		t.Fatal("identity lost")
	}
	for _, id := range []string{"legacy-00", "", "bad", "legacy-1"} {
		row := strings.Replace(entry, "{", `{"id":"`+id+`",`, 1)
		if deskEvents([]byte("["+row+","+row+"]")) || deskEvents([]byte("["+entry+","+row+"]")) {
			t.Fatal("mixed or duplicate IDs accepted")
		}
	}
}

func TestClockAuthority(t *testing.T) {
	now := time.Now()
	ms := now.UnixMilli()
	db, err := store.Create(filepath.Join(t.TempDir(), "desk"), newDesk(now))
	if err != nil {
		t.Fatal(err)
	}
	a := newApp(db)
	send := func(seq int, ops string, code int) {
		t.Helper()
		body := fmt.Sprintf(`{"id":"0123456789abcdef0123456789abcdef:%d","seq":"%d","baseRevision":"%d","kind":"Commit","args":[%s]}`, seq, seq, seq, ops)
		before := db.View().Generation
		if w := submit(a, body); w.Code != code {
			t.Fatalf("got %d, want %d", w.Code, code)
		}
		if code != 200 && before != db.View().Generation {
			t.Fatal("rejected clock wrote a revision")
		}
	}
	sample := func(n int64) string { return fmt.Sprintf(`{"kind":"SampleClock","value":%d},`, n) }
	start := func(end int64) string {
		return sample(ms) + fmt.Sprintf(`{"kind":"Start","duration":25,"end":%d,"left":1500,"rest":false,"localSelected":true,"day":""}`, end)
	}
	send(1, fmt.Sprintf(`{"kind":"NextDay","value":"%s"}`, now.AddDate(0, 0, 1).Format(time.DateOnly)), 423)
	send(1, start(ms+1000), 423)
	send(1, start(ms+1500000), 200)
	finish := fmt.Sprintf(`{"kind":"Finish","duration":25,"end":0,"left":0,"rest":false,"localSelected":false,"day":"%s"}`, now.Format(time.DateOnly))
	send(2, sample(ms+1500000)+finish, 423)
	send(2, sample(ms)+`{"kind":"Pause","duration":25,"end":0,"left":1,"rest":false,"localSelected":true,"day":""}`, 423)
	send(2, sample(ms+10000000)+`{"kind":"SampleClock","value":1}`, 423)
}

func TestClockDriftAndCreditDate(t *testing.T) {
	now := time.Date(2026, 1, 2, 0, 0, 1, 0, time.FixedZone("desk", 19800))
	a := &app{}
	a.anchorClock(now)
	raw := []byte(fmt.Sprintf(`{"end":%d}`, now.Add(-2*time.Second).UnixMilli()))
	op := fields{"kind": encoded("Finish"), "day": encoded("2026-01-01")}
	check := func(want bool) {
		t.Helper()
		if a.plausibleClock(raw, []fields{op}, now) != want {
			t.Fatal("incorrect settlement decision")
		}
	}
	check(true)
	op["day"] = encoded("2026-01-02")
	check(false)
	op["day"] = encoded("2026-01-01")
	a.wallBase -= 3000
	check(false)
	a.wallBase += 124000
	check(false)
}
