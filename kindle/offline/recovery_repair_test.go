package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kindle-desk/panel/internal/store"
)

// The note is told in this launch even when its mark could not be saved, and
// only until someone closes it.
func TestRebuiltNoteWithoutItsMark(t *testing.T) {
	a := openDesk(t, filepath.Join(privateRoot(t), "desk"), newDesk(time.Now()))
	told := func() bool {
		w := httptest.NewRecorder()
		a.view(w)
		var v struct{ Repaired bool }
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
		return v.Repaired
	}
	a.rebuilt.Store(true)
	if !told() || !told() {
		t.Fatal("not told")
	}
	a.serveKept(httptest.NewRecorder(), rebuiltMark)
	if told() {
		t.Fatal("told again after it was closed")
	}
}

// A power cut during a save can leave one of the two copies unreadable. The
// desk used to stay closed for good, and the only way out was a USB cable
// and a Mac, though the other copy was whole.
func TestDeskOpensWithOneDamagedCopy(t *testing.T) {
	for _, c := range []struct {
		edits int
		slot  string
		want  string // the theme the desk opens with
	}{
		{0, "state.A", "pixel"}, {0, "state.B", "pixel"}, // a desk never edited
		{1, "state.A", "press"}, // the older copy: nothing is lost
		{1, "state.B", "pixel"}, // the newest copy: its one save is lost
		{2, "state.B", "press"}, {2, "state.A", "press"},
		{3, "state.A", "quiet"}, {3, "state.B", "press"},
	} {
		dir := filepath.Join(privateRoot(t), "desk")
		a := openDesk(t, dir, newDesk(time.Now()))
		for i, op := range []fields{set("theme", "press"), set("pet", "owl"), set("theme", "quiet")}[:c.edits] {
			edit(t, a, op)
			_ = i
		}
		if err := os.WriteFile(filepath.Join(dir, c.slot), []byte(`{"record":`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Open(dir); err == nil {
			t.Fatal("the store opened a damaged pair by itself")
		}
		db, repaired, err := openStore(dir)
		if err != nil || !repaired {
			t.Fatal(c, "the desk stayed closed:", err)
		}
		r, ok := readRecord(db.View())
		if !ok {
			t.Fatal(c, "the rebuilt save is not a valid desk")
		}
		expect(t, r.State, map[string]string{"theme": `"` + c.want + `"`})
		// The desk takes edits again, and the next start needs no repair.
		b := newApp(db)
		b.dir, b.grant = dir, ""
		edit(t, b, set("face", "digital"))
		db, repaired, err = openStore(dir)
		if err != nil || repaired {
			t.Fatal(c, "not whole at the next start:", repaired, err)
		}
		r, _ = readRecord(db.View())
		expect(t, r.State, map[string]string{"theme": `"` + c.want + `"`, "face": `"digital"`})
		kept, _ := filepath.Glob(filepath.Join(dir, "damaged-*"))
		if data, _ := os.ReadFile(kept[0]); len(kept) != 1 || !strings.HasPrefix(string(data), `{"record":`) {
			t.Fatal(c, "the damaged copy was not kept:", kept)
		}
	}
}

// With neither copy readable there is nothing to rebuild from.
func TestDeskStaysClosedWithNoWholeCopy(t *testing.T) {
	dir := filepath.Join(privateRoot(t), "desk")
	edit(t, openDesk(t, dir, newDesk(time.Now())), set("theme", "press"))
	for _, slot := range []string{"state.A", "state.B"} {
		if err := os.WriteFile(filepath.Join(dir, slot), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if db, repaired, err := openStore(dir); err == nil || repaired || db != nil {
		t.Fatal("opened from nothing")
	}
	if kept, _ := filepath.Glob(filepath.Join(dir, "damaged-*")); len(kept) != 0 {
		t.Fatal("files were moved")
	}
}
