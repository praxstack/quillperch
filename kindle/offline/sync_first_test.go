package main

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func copiesIn(t *testing.T, home string) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(home, "before-*.json"))
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// The first meeting can be undone on both devices with the ordinary restore.
func TestTheFirstMeetingCanBeUndone(t *testing.T) {
	day := deskToday()
	picture := fields{"kind": encoded("AddWallpaper"), "value": encoded(map[string]any{"id": strings.Repeat("0", 63) + "1", "name": "Sea"})}
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.mac, set("pet", "owl"), setTask(0, "Mac first", day), note("From the Mac"))
	edit(t, p.reader, set("pet", "rabbit"), setTask(0, "Kindle first", day), picture,
		fields{"kind": encoded("SaveDraft"), "name": encoded("card"), "value": encoded(map[string]string{"q": "half", "a": ""})})
	before := map[*app]record{}
	for _, a := range []*app{p.mac, p.reader} {
		before[a], _ = a.current()
	}
	p.meet()
	p.put(p.mac, addEvent(1))
	p.meet()
	for a, home := range map[*app]string{p.mac: p.macPeer.home, p.reader: p.readerPeer.home} {
		files := copiesIn(t, home)
		if len(files) != 1 {
			t.Fatal("copies:", files)
		}
		if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0600 {
			t.Fatal("private", err)
		}
		seen, _, err := inspectDesk(files[0])
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(privateRoot(t), "undone")
		if err := transfer("restore", dir, files[0], seen.Digest); err != nil {
			t.Fatal(err)
		}
		r, err := openDesk(t, dir, nil).current()
		if err != nil || string(canonicalState(r.State)) != string(canonicalState(before[a].State)) {
			t.Fatalf("restored\n%s\nwant\n%s", r.State, before[a].State)
		}
	}
	// Unpairing removes the key and keeps the copy, and pairing again works.
	home := p.readerPeer.home
	if err := forgetPeer(home); err != nil || len(copiesIn(t, home)) != 1 {
		t.Fatal("forget", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "identity.key")); !os.IsNotExist(err) {
		t.Fatal("the key is still there")
	}
	if _, err := createIdentity(home, readerName); err != nil || len(copiesIn(t, home)) != 1 {
		t.Fatal("pair again", err)
	}
	if _, err := createIdentity(home, readerName); err == nil {
		t.Fatal("replaced a key")
	}
}

// A nearly empty Mac desk whose last save is the newest changes nothing on the
// Kindle. Turning to a new day is such a save.
func TestTheKindleWinsTheFirstMeeting(t *testing.T) {
	next := encoded("2024-01-02")
	for _, sleeps := range []bool{false, true} {
		for _, touched := range []bool{false, true} {
			p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
			p.put(p.reader, set("theme", "press"), set("rotation", "left"), set("view", "clock"), set("face", "digital"), setTask(0, "Kindle", "2024-01-01"))
			time.Sleep(3 * time.Millisecond)
			if touched {
				p.put(p.mac, set("theme", "quiet"), set("rotation", "right"), set("view", "photo"), set("face", "analogue"),
					setTask(0, "Mac loses", "2024-01-01"), setTask(1, "Mac fills", "2024-01-01"), planFor("2024-01-03", "Mac plan"))
			}
			p.put(p.mac, fields{"kind": encoded("NextDay"), "value": next})
			if !sleeps {
				time.Sleep(3 * time.Millisecond)
				p.put(p.reader, fields{"kind": encoded("NextDay"), "value": next})
			}
			got := p.meet()
			want := map[string]string{"theme": `"press"`, "rotation": `"left"`, "view": `"clock"`, "face": `"digital"`, "tasks": `["Kindle","","",""]`}
			if touched {
				want["tasks"] = `["Kindle","Mac fills","",""]`
				if !strings.Contains(string(parts(t, got.State)["tomorrow"]), "Mac plan") {
					t.Fatal("the plan is gone")
				}
			}
			expect(t, got.State, want)
			for _, a := range []*app{p.mac, p.reader} {
				said := ""
				for _, name := range a.keptNames() {
					items, _ := a.readKept(name)
					said += string(encoded(items))
				}
				if strings.Contains(said, "Mac loses") != touched || strings.Contains(said, "Mac fills") || strings.Contains(said, "Mac plan") {
					t.Fatal("offered:", said)
				}
			}
			p.stopHub()
		}
	}
}

// An untouched Kindle takes the whole desk of the Mac.
func TestAnEmptyKindleTakesTheMacDesk(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.mac, set("theme", "press"), setTask(2, "Mac", "2024-01-01"), planFor("2024-01-03", "Later"), note("Words"), addEvent(1),
		timerOp("Reset", 0, 3000, 50, true, ""))
	want := p.desk(p.mac)
	time.Sleep(3 * time.Millisecond)
	p.put(p.reader, fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")})
	got := p.meet()
	a, b := parts(t, want.State), parts(t, got.State)
	for _, key := range []string{"theme", "tasks", "tomorrow", "journal", "events", "duration", "left"} {
		if !same(a[key], b[key]) {
			t.Fatal(key, string(b[key]), "want", string(a[key]))
		}
	}
}

// Without room for the copy nothing is joined, and both devices say so.
func TestNothingIsJoinedWithoutACopy(t *testing.T) {
	defer func(old func(string) uint64) { freeSpace = old }(freeSpace)
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.mac, set("pet", "owl"))
	p.put(p.reader, set("pet", "rabbit"))
	was := [2]string{p.desk(p.mac).ID, p.desk(p.reader).ID}
	for _, full := range []string{p.readerPeer.home, p.macPeer.home} {
		freeSpace = func(dir string) uint64 {
			if dir == full {
				return spareSpace
			}
			return 1 << 30
		}
		if err := p.twin.round(context.Background()); !errors.Is(err, errCopy) {
			t.Fatal(full, err)
		}
		if [2]string{p.desk(p.mac).ID, p.desk(p.reader).ID} != was || len(copiesIn(t, full)) != 0 {
			t.Fatal("joined without a copy")
		}
	}
	if state, _ := p.hub.status.get(); state != "copy" {
		t.Fatal("the Mac says", state)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	p.reaches(p.twin.status, "copy")
	stop()
	<-done
	freeSpace = func(string) uint64 { return 1 << 30 }
	expect(t, p.meet().State, map[string]string{"pet": `"rabbit"`})
}

// Many saves after a lost answer do not hide the one the Mac saw.
func TestALostAnswerIsRememberedThroughManySaves(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.mac, addEvent(1))
	p.meet()
	p.put(p.reader, set("pet", "rabbit"))
	p.put(p.mac, set("theme", "press"))
	p.lose()
	p.put(p.reader, fields{"kind": encoded("RemoveEvent"), "index": encoded(0), "value": rowsOf(parts(t, p.desk(p.reader).State)["events"])[0]})
	for i := 0; i < receiptLimit+5; i++ {
		p.put(p.reader, set("quoteStep", i+1))
	}
	if n := len(rowsOf(parts(t, p.meet().State)["events"])); n != 0 {
		t.Fatal("a removed event came back")
	}
}

// A Mac desk put back by hand has met this Kindle. What it said then is old, but
// a choice made on it since is not.
func TestAMacCopyPutBackKeepsLaterChoices(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.reader, set("pet", "rabbit"), set("theme", "press"))
	p.meet()
	p.stopHub()
	p.macDir = filepath.Join(privateRoot(t), "restored")
	p.mac = openDesk(t, p.macDir, deskWith(t, newDesk(mergeDay), set("pet", "cat"), set("theme", "quiet"), set("face", "digital")))
	p.startHub()
	p.hub.s.observe() // as soon as the desk opens
	time.Sleep(3 * time.Millisecond)
	p.put(p.mac, set("pet", "owl"))
	expect(t, p.meet().State, map[string]string{"pet": `"owl"`, "theme": `"press"`, "face": `"both"`})
}

func TestTheFirstMeetingAndTimers(t *testing.T) {
	end := mergeDay.Add(time.Hour).UnixMilli()
	reset, paused := timerOp("Reset", 0, 3000, 50, true, ""), timerOp("Pause", 0, 700, 25, true, "")
	running := func(ops ...fields) []byte { return deskWith(t, newDesk(mergeDay), append(ops, set("pet", "owl"))...) }
	start := timerOp("Start", end, 1500, 25, true, "")
	for _, side := range []struct {
		kindle, mac []byte
		end, left   string
	}{
		{running(), running(start), encodedInt(end), "1500"},
		{running(start), running(reset), encodedInt(end), "1500"},
		{running(start, paused), running(start), "0", "700"},
		{running(start, paused), running(), "0", "700"},
		{running(), running(start, paused), "0", "700"},
	} {
		got := parts(t, mergeMeeting(nil, side.mac, side.kindle, at(9), at(1), true).State)
		if encodedInt(integer(got["end"])) != side.end || encodedInt(integer(got["left"])) != side.left {
			t.Errorf("end %s left %s want %s %s", got["end"], got["left"], side.end, side.left)
		}
	}
}

func encodedInt(n int64) string { return string(encoded(n)) }

func TestAKeptNameIsCheckedBeforeAnyFile(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	raw := encoded(keptFile{Items: []leftover{{Kind: "note", Text: "x"}}})
	for _, name := range []string{"state.A", "../mac/state.A", "/", "nothing"} {
		if p.mac.takeKept(name, raw) == nil {
			t.Error("told whether this exists:", name)
		}
	}
}

func TestSyncNowMarksNeverGoBack(t *testing.T) {
	for i := 0; i < 300; i++ {
		k := asking{a: newApp(nil)}
		var work sync.WaitGroup
		for n := int64(1); n <= 40; n++ {
			work.Add(1)
			go func() { defer work.Done(); k.settle(n) }()
		}
		work.Wait()
		if got := k.settled.Load(); got != 40 {
			t.Fatal("went back to", got)
		}
	}
}

// Text put away on the reader stays away, however much the Mac still offers.
func TestTextPutAwayDoesNotComeBack(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	total := 2*maxKeptFiles + 5
	for i := 0; i < total; i++ {
		if err := p.mac.noteKept(string(encoded(leftover{Day: "2024-01-01", Text: fmt.Sprint("Text ", i)}))); err != nil {
			t.Fatal(err)
		}
	}
	seen := map[string]bool{}
	for round := 0; round < total+5; round++ {
		p.put(p.mac, set("quoteStep", round+1))
		p.meet()
		for _, name := range p.reader.keptNames() {
			if seen[name] {
				t.Fatal("came back in round", round)
			}
			seen[name] = true
			p.reader.serveKept(httptest.NewRecorder(), name)
		}
	}
	if len(seen) != total {
		t.Fatal("shown:", len(seen))
	}
}

func TestPendingCopyReplacedOnlyUntilSuccess(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer func(old func(string) uint64) { freeSpace = old }(freeSpace)
	freeSpace = func(dir string) uint64 {
		if dir == p.macPeer.home {
			return 0
		}
		return 1 << 30
	}
	for _, pet := range []string{"owl", "rabbit", "cat"} {
		p.put(p.reader, set("pet", pet))
		if err := p.twin.round(context.Background()); !errors.Is(err, errCopy) {
			t.Fatal(err)
		}
		files := copiesIn(t, p.readerPeer.home)
		if len(files) != 1 {
			t.Fatal(files)
		}
		_, raw, err := inspectDesk(files[0])
		if err != nil || shared(raw).ID != p.desk(p.reader).ID {
			t.Fatal("wrong backup", err)
		}
		p.restartTwin()
	}
	freeSpace = func(string) uint64 { return 1 << 30 }
	p.put(p.mac, set("theme", "press"))
	for _, pet := range []string{"owl", "rabbit"} {
		p.put(p.mac, set("pet", pet))
		if err := p.hub.s.keepCopy(p.desk(p.mac).State); err != nil {
			t.Fatal(err)
		}
		if files := copiesIn(t, p.macPeer.home); len(files) != 1 {
			t.Fatal(files)
		}
		p.restartHub()
	}
	p.meet()
	p.restartTwin()
	p.restartHub()
	for _, s := range []*syncState{p.twin.s, p.hub.s} {
		files := copiesIn(t, s.home)
		if len(files) != 1 || s.file.Pending != "" {
			t.Fatal(files, s.file.Pending)
		}
		original, err := os.ReadFile(files[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, pet := range []string{"cat", "owl"} {
			if err := s.keepCopy(deskWith(t, newDesk(mergeDay), set("pet", pet))); err != nil {
				t.Fatal(err)
			}
			if len(copiesIn(t, s.home)) != 2 {
				t.Fatal("extra copy")
			}
		}
		after, err := os.ReadFile(files[0])
		if err != nil || string(after) != string(original) {
			t.Fatal("successful copy changed", err)
		}
	}
}

// Pairing again joins the same two desks, which still remember each other.
// It used to count as a first meeting: the Kindle's older values won, and the
// Mac's newer choices were undone without a word.
func TestPairingAgainKeepsWhatIsNewer(t *testing.T) {
	today := deskToday()
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.reader, set("theme", "press"), setTask(0, "Shared priority", today), setTask(1, "Done with later", today))
	p.meet()
	time.Sleep(5 * time.Millisecond)
	edit(t, p.mac, set("theme", "quiet"), set("pet", "owl"), setTask(0, "Mac newer priority", today), setTask(1, "", today))
	time.Sleep(5 * time.Millisecond)
	edit(t, p.reader, set("face", "digital"))
	before := len(copiesIn(t, p.macPeer.home)) + len(copiesIn(t, p.readerPeer.home))

	// New keys on both devices. The desks and what they remember stay.
	p.stopHub()
	p.twin.link.CloseIdleConnections()
	p.macPeer, p.readerPeer = pairFixture(t)
	p.mac, p.reader = openDesk(t, p.macDir, nil), openDesk(t, p.rDir, nil)
	p.address = ""
	p.startHub()
	p.startTwin()
	got := p.meet()
	expect(t, got.State, map[string]string{"theme": `"quiet"`, "pet": `"owl"`, "face": `"digital"`, "tasks": `["Mac newer priority","","",""]`})
	for _, a := range []*app{p.mac, p.reader} {
		if names := a.keptNames(); len(names) != 0 {
			items, _ := a.readKept(names[0])
			t.Fatal("something was put aside:", string(encoded(items)))
		}
	}
	// As at any joining, each device first keeps a copy of its own desk.
	if after := len(copiesIn(t, p.macPeer.home)) + len(copiesIn(t, p.readerPeer.home)); after != 2 || before != 2 {
		t.Fatal("copies kept before and after:", before, after)
	}
	p.stopHub()
}

// A Kindle that remembers one Mac is paired with another. Nothing either
// desk holds may vanish without a word, and both keep a copy first.
func TestPairingWithAnotherMacLosesNothing(t *testing.T) {
	today := deskToday()
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	edit(t, p.reader, set("theme", "press"), setTask(0, "Kindle priority", today))
	p.meet()
	p.stopHub()
	p.twin.link.CloseIdleConnections()

	p.macDir = filepath.Join(privateRoot(t), "another")
	p.macPeer, p.readerPeer = pairFixture(t)
	p.mac, p.reader = openDesk(t, p.macDir, newDesk(time.Now())), openDesk(t, p.rDir, nil)
	edit(t, p.mac, setTask(0, "Other Mac priority", today), setTask(1, "Other Mac fills", today))
	p.address = ""
	p.startHub()
	p.startTwin()
	got := p.meet()
	held := string(got.State)
	for _, a := range []*app{p.mac, p.reader} {
		for _, name := range a.keptNames() {
			items, _ := a.readKept(name)
			held += string(encoded(items))
		}
	}
	for _, text := range []string{"Kindle priority", "Other Mac priority", "Other Mac fills"} {
		if !strings.Contains(held, text) {
			t.Fatal("lost without a word:", text)
		}
	}
	if n := len(copiesIn(t, p.macPeer.home)) + len(copiesIn(t, p.readerPeer.home)); n != 2 {
		t.Fatal("copies kept:", n)
	}
	p.stopHub()
}

// The Kindle's last save does not survive a power cut. Edits it saved well
// before that, while away from the Mac, used to lose to the Mac's older values
// at the next sync, because every edit time was thrown away.
func TestALostSaveCostsOnlyItself(t *testing.T) {
	today := deskToday()
	for _, how := range []string{"both copies went back", "the newest copy is unreadable"} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		edit(t, p.mac, set("theme", "quiet"), setTask(0, "Shared priority", today))
		p.meet()
		p.stopHub()
		time.Sleep(5 * time.Millisecond)
		edit(t, p.reader, set("theme", "press"))
		edit(t, p.reader, setTask(0, "Kindle offline priority", today))
		p.twin.s.observe() // the page was open: the edits were looked at
		slots := map[string][]byte{}
		for _, name := range []string{"state.A", "state.B"} {
			slots[name], _ = os.ReadFile(filepath.Join(p.rDir, name))
		}
		edit(t, p.reader, set("pet", "owl"))
		p.twin.s.observe()
		p.twin.s.remember()
		newest := "state.A"
		if p.reader.db.View().Generation%2 == 0 {
			newest = "state.B"
		}
		p.twin.link.CloseIdleConnections()
		if how == "both copies went back" {
			for name, data := range slots {
				if err := os.WriteFile(filepath.Join(p.rDir, name), data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			p.reader = openDesk(t, p.rDir, nil)
		} else {
			if err := os.WriteFile(filepath.Join(p.rDir, newest), []byte("cut"), 0600); err != nil {
				t.Fatal(err)
			}
			db, repaired, err := openStore(p.rDir)
			if err != nil || !repaired {
				t.Fatal(err)
			}
			p.reader = newApp(db)
			p.reader.dir, p.reader.grant = p.rDir, ""
		}
		p.startTwin()
		p.restartHub()
		got := p.meet()
		t.Run(how, func(t *testing.T) {
			expect(t, got.State, map[string]string{"theme": `"press"`, "pet": `"cat"`, "tasks": `["Kindle offline priority","","",""]`})
		})
		p.stopHub()
	}
}
