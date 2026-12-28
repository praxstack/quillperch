package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A backup restored in place of a paired desk meets the Kindle as a new desk
// would. The Kindle's own values win, notes from both are joined, and each side
// keeps a copy of what it had.
func TestARestoredDeskMeetsTheKindleAgain(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	note := func(text string) fields {
		return fields{"kind": encoded("SaveNote"), "name": encoded(deskToday()), "value": encoded(text)}
	}
	p.meet()
	edit(t, p.mac, set("pet", "owl"), note("Early"))
	p.meet()
	file := filepath.Join(privateRoot(t), "a.json")
	if err := p.mac.backUp(file); err != nil {
		t.Fatal(err)
	}
	if p.mac.backUp(file) == nil || p.mac.backUp(filepath.Join(p.macDir, "b.json")) == nil {
		t.Fatal("replaced a backup or wrote into the desk")
	}
	edit(t, p.mac, set("pet", "fox"))
	edit(t, p.reader, note("Late"))
	p.meet()
	before := len(copiesIn(t, p.macPeer.home))

	seen, _, err := inspectDesk(file)
	if err != nil {
		t.Fatal(err)
	}
	p.stopHub()
	p.macDir = filepath.Join(privateRoot(t), "mac")
	if err := restoreDesk(file, p.macDir, seen.Digest); err != nil {
		t.Fatal(err)
	}
	p.mac = openDesk(t, p.macDir, nil)
	p.startHub()
	got := p.meet()
	var desk struct {
		Pet     string
		Journal map[string]string
	}
	json.Unmarshal(got.State, &desk)
	words := desk.Journal[deskToday()]
	t.Log(desk.Pet, words)
	if desk.Pet != "fox" || !strings.Contains(words, "Late") || !strings.Contains(words, "Early") {
		t.Fatal("lost words or the Kindle's values", desk)
	}
	if len(copiesIn(t, p.macPeer.home)) != before+1 {
		t.Fatal("no copy of the restored desk", before)
	}
}
