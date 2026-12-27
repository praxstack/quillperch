package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func addEvent(n int) fields {
	return fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(n)}
}

func setTask(i int, text, day string) fields {
	return fields{"kind": encoded("SetPriority"), "index": encoded(i), "value": encoded(text), "day": encoded(day)}
}

func planFor(day, first string) fields {
	return fields{"kind": encoded("PlanTomorrow"), "value": encoded(map[string]any{"date": day, "tasks": []string{first, "", "", ""}})}
}

func rollTo(day string) fields {
	return fields{"kind": encoded("NextDay"), "value": encoded(day)}
}

// An older copy of a desk is put back by hand, on either device, with or without
// the sync files of that time beside it, or with none, right after the first meeting or later, and is then
// edited until it has as many saves as were lost.
func TestPuttingBackAnOlderCopyDeletesNothing(t *testing.T) {
	for _, onMac := range []bool{false, true} {
		for _, files := range [][]string{{"state.A", "state.B"}, {"state.A", "state.B", "no sync files"}, {"state.A", "state.B", "sync.json", "edited.json"}} {
			for _, meetings := range []int{0, 1, 3} {
				for _, later := range []int{0, 1, 9} {
					name := fmt.Sprint("mac ", onMac, " files ", len(files), " meetings ", meetings, " later ", later)
					p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
					side, dir := p.reader, p.rDir
					if onMac {
						side, dir = p.mac, p.macDir
					}
					for i := 0; i < meetings; i++ {
						p.put(side, set("quoteStep", i+1))
						p.meet()
					}
					p.put(side, set("pet", "rabbit"))
					p.hub.s.remember()
					p.twin.s.remember()
					old := map[string][]byte{}
					for _, f := range files {
						old[f], _ = os.ReadFile(filepath.Join(dir, f))
					}
					for i := 0; i < 3; i++ {
						p.put(side, addEvent(i))
					}
					p.put(side, note("Written after the copy"))
					p.meet()
					p.stopHub()
					for f, data := range old {
						if data != nil {
							os.WriteFile(filepath.Join(dir, f), data, 0600)
						}
					}
					if len(files) == 3 {
						os.Remove(filepath.Join(dir, "sync.json"))
						os.Remove(filepath.Join(dir, "edited.json"))
					}
					p.restartHub()
					p.restartTwin()
					side = p.reader
					if onMac {
						side = p.mac
					}
					for i := 0; i < later; i++ {
						p.put(side, set("quoteStep", 100+i))
					}
					p.meet()
					m := parts(t, p.meet().State)
					if len(rowsOf(m["events"])) != 3 || !strings.Contains(string(m["journal"]), "after the copy") {
						t.Error(name, "events", len(rowsOf(m["events"])), "journal", string(m["journal"]))
					}
					p.stopHub()
				}
			}
		}
	}
}

// What an older copy says is old, whenever that copy was saved.
func TestAnOlderCopyDoesNotWinOverALaterChoice(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.reader, set("pet", "rabbit"))
	p.meet()
	p.put(p.mac, set("pet", "owl"), timerOp("Reset", 0, 3000, 50, true, ""))
	p.put(p.reader, set("theme", "press")) // the copy is saved after that choice
	old := map[string][]byte{}
	for _, f := range []string{"state.A", "state.B"} {
		old[f], _ = os.ReadFile(filepath.Join(p.rDir, f))
	}
	p.put(p.reader, set("quoteStep", 1))
	p.meet()
	for f, data := range old {
		os.WriteFile(filepath.Join(p.rDir, f), data, 0600)
	}
	p.restartTwin()
	expect(t, p.meet().State, map[string]string{"pet": `"owl"`, "theme": `"press"`, "duration": "50", "left": "3000"})
}

// The copy is put back right after a save whose link was not settled yet.
func TestAnOlderCopyIsNoticedByAnUnsettledSave(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	old := map[string][]byte{}
	for _, f := range []string{"state.A", "state.B"} {
		old[f], _ = os.ReadFile(filepath.Join(p.rDir, f))
	}
	p.put(p.reader, addEvent(1))
	p.put(p.reader, addEvent(2))
	p.put(p.mac, set("pet", "owl"))
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(p.twin.s.path("sync.json")); !bytes.Contains(raw, []byte(`"next"`)) {
		t.Fatal("fixture: the save is settled")
	}
	for f, data := range old {
		os.WriteFile(filepath.Join(p.rDir, f), data, 0600)
	}
	p.restartTwin()
	for i := 0; i < 5; i++ {
		p.put(p.reader, set("quoteStep", i+1))
	}
	if n := len(rowsOf(parts(t, p.meet().State)["events"])); n != 2 {
		t.Fatal("events:", n)
	}
}

// The number and the base of a request must both fit, or a missing row is not a
// deletion.
func TestOnlyTheRepeatedRequestCountsAsRepeated(t *testing.T) {
	for _, wrong := range []bool{false, true} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.meet()
		p.put(p.reader, addEvent(1))
		p.lose()
		p.put(p.reader, fields{"kind": encoded("RemoveEvent"), "index": encoded(0), "value": eventRow(1)})
		if wrong {
			p.twin.s.file.Link.N += 7
		}
		if got := len(rowsOf(parts(t, p.meet().State)["events"])); (got == 1) != wrong {
			t.Fatal("wrong number:", wrong, "events:", got)
		}
	}
}

// After a power cut the number of a save is not enough. Some other edit may
// have taken it.
func TestAnInterruptedSaveIsKnownByItsContents(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	before := p.twin.s.file.Link
	next := before
	next.Base = strings.Repeat("a", 64)
	r, _ := p.reader.current()
	broken := syncFile{Link: before, Next: &next, Seq: r.Sequence + 1, Digest: strings.Repeat("b", 64)}
	p.put(p.reader, set("pet", "owl")) // takes that number
	if p.twin.s.save(broken) != nil {
		t.Fatal("fixture")
	}
	p.restartTwin()
	if p.twin.s.file.Link.Base != before.Base {
		t.Fatal("took another save for the interrupted one")
	}
	expect(t, p.meet().State, map[string]string{"pet": `"owl"`})
}

func TestAFolderSyncErrorIsReported(t *testing.T) {
	was := syncFolder
	defer func() { syncFolder = was }()
	path := filepath.Join(privateRoot(t), "x")
	syncFolder = func(*os.File) error { return errors.New("synthetic") }
	if replaceFile(path, []byte("1")) == nil {
		t.Fatal("an unsynced folder was reported as saved")
	}
}

// With equal times both devices must still choose the same side.
func TestEqualTimesChooseOneSideEverywhere(t *testing.T) {
	base := newDesk(mergeDay)
	a, b := deskWith(t, base, set("pet", "owl")), deskWith(t, base, set("pet", "rabbit"))
	x, y := merge3(base, a, b, 5, 5), merge3(base, b, a, 5, 5)
	if shared(x).ID != shared(y).ID {
		t.Fatal(string(x), string(y))
	}
	// Written down, so another version chooses alike.
	expect(t, x, map[string]string{"pet": `"rabbit"`})
}

// The day of a timer depends on the zone of the device, so both may file it
// under the day before or after the one in UTC.
func TestOneTimerCountsOnceOnANeighbouringDay(t *testing.T) {
	end := mergeDay.UnixMilli()
	running := deskWith(t, newDesk(mergeDay), timerOp("Start", end, 1500, 25, true, ""))
	for _, day := range []string{"2023-12-31", "2024-01-01", "2024-01-02"} {
		done := deskWith(t, running, tickAt(end), timerOp("Finish", 0, 0, 25, false, day))
		expect(t, merge3(running, done, deskWith(t, done, set("pet", "owl")), 1, 2), map[string]string{"history": fmt.Sprintf(`{%q:25}`, day)})
	}
}

// Yesterday's priority never replaces today's plan, whenever they were written
// and wherever midnight was noticed.
func TestAPlanBeatsYesterdaysPriority(t *testing.T) {
	const today, next = "2024-01-01", "2024-01-02"
	hour := int64(3600000)
	start := mergeDay.UnixMilli()
	base := deskWith(t, newDesk(mergeDay), setTask(0, "old", today))
	for _, planned := range []int64{10, 22} {
		mac := deskWith(t, base, setTask(0, "noon", today))
		reader := deskWith(t, base, planFor(next, "PLAN"))
		a := edits{Ms: map[string]int64{"": start, "task0": start + 12*hour}, For: map[string]string{"task0": today}}
		b := edits{Ms: map[string]int64{"": start, "tomorrow": start + planned*hour}, For: map[string]string{"task0": today}}
		for rolls := 0; rolls < 4; rolls++ {
			x, y, whenX, whenY := mac, reader, a, b
			if rolls&1 != 0 {
				whenX, x = whenX.rolled(parts(t, x), next), deskWith(t, x, rollTo(next))
			}
			if rolls&2 != 0 {
				whenY, y = whenY.rolled(parts(t, y), next), deskWith(t, y, rollTo(next))
			}
			got := mergeDesks(base, x, y, whenX, whenY)
			if rolls == 0 {
				got.State = deskWith(t, got.State, rollTo(next))
			} else if got.Edits.For["task0"] != next || got.Edits.at("task0") != start+planned*hour {
				t.Fatal("the plan's own time was lost", got.Edits)
			}
			expect(t, got.State, map[string]string{"tasks": `["PLAN","noon","",""]`})
			// What is written today replaces the plan.
			late := whenX.rolled(parts(t, x), next)
			late.Ms["task0"], late.For["task0"] = start+30*hour, next
			fresh := x
			if rolls&1 == 0 {
				fresh = deskWith(t, x, rollTo(next))
			}
			expect(t, mergeDesks(base, deskWith(t, fresh, setTask(0, "morning", next)), y, late, whenY).State, map[string]string{"tasks": `["morning","","",""]`})
		}
	}
	// Of two plans the later one counts.
	first, second := deskWith(t, base, planFor(next, "A"), rollTo(next)), deskWith(t, base, planFor(next, "B"), rollTo(next))
	early, late := edits{Ms: map[string]int64{"tomorrow": 1}}, edits{Ms: map[string]int64{"tomorrow": 2}}
	early, late = early.rolled(parts(t, deskWith(t, base, planFor(next, "A"))), next), late.rolled(parts(t, deskWith(t, base, planFor(next, "B"))), next)
	expect(t, mergeDesks(base, first, second, early, late).State, map[string]string{"tasks": `["B","old","",""]`})
	expect(t, mergeDesks(base, first, second, late, early).State, map[string]string{"tasks": `["A","old","",""]`})
}

// The same through two real desks: each notes the day of its own edits.
func TestAPlanSurvivesANightApart(t *testing.T) {
	const next = "2024-01-02"
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.put(p.reader, planFor(next, "PLAN"))
	p.put(p.mac, setTask(0, "written later, for yesterday", "2024-01-01"))
	p.put(p.mac, rollTo(next))
	p.put(p.reader, rollTo(next))
	expect(t, p.meet().State, map[string]string{"tasks": `["PLAN","","",""]`})
	p.put(p.reader, setTask(0, "today", next))
	expect(t, p.meet().State, map[string]string{"tasks": `["today","","",""]`})
}

// The Mac slept through a timer of its own, which the Kindle never saw.
func TestAnOldTimerRunningOutLeavesANewerOneAlone(t *testing.T) {
	end := mergeDay.UnixMilli()
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.put(p.mac, timerOp("Start", end, 1500, 25, true, ""))
	p.put(p.reader, timerOp("Reset", 0, 3000, 50, true, ""), timerOp("Start", end+2400000, 3000, 50, true, ""))
	p.put(p.mac, tickAt(end), timerOp("Finish", 0, 0, 25, false, "2024-01-01"))
	expect(t, p.meet().State, map[string]string{"end": fmt.Sprint(end + 2400000), "duration": "50", "history": `{"2024-01-01":25}`})
}

func TestARepeatedRequestIsRefused(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	d := p.desk(p.reader)
	link := p.twin.s.file.Link
	p.twin.turn++
	q := syncRequest{Session: p.twin.session, Began: p.twin.began, Turn: p.twin.turn, Now: time.Now().UnixMilli(), N: link.N, Base: link.Base, ID: d.ID}
	for _, want := range []int{200, http.StatusGone} {
		if _, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(q), syncBody); err != nil || code != want {
			t.Fatal(code, want, err)
		}
	}
}

func TestDifferentClocksAreNamedOnTheMac(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.twin.now = func() int64 { return time.Now().Add(-time.Hour).UnixMilli() }
	if err := p.twin.round(context.Background()); !errors.Is(err, errClock) {
		t.Fatal(err)
	}
	if state, _ := p.hub.status.get(); state != "connected" {
		t.Fatal("said so at once:", state)
	}
	p.hub.mu.Lock()
	p.hub.doubt = p.hub.doubt.Add(-clockDoubt)
	p.hub.mu.Unlock()
	_ = p.twin.round(context.Background())
	if state, _ := p.hub.status.get(); state != "clock" {
		t.Fatal(state)
	}
	p.twin.now = func() int64 { return time.Now().UnixMilli() }
	p.meet()
	if state, _ := p.hub.status.get(); state != "connected" {
		t.Fatal(state)
	}
}

func TestKeptFilesStayFew(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	big := deskCopy{ID: strings.Repeat("a", 64), State: encoded(strings.Repeat("x", 40<<10))}
	add := func(n int) string {
		other := fmt.Sprintf("%064x", n+1)
		other = other[52:] + other[:52]
		if p.mac.keepLeft(big, deskCopy{ID: other}, []leftover{{Kind: "note", Day: "2024-01-01", Text: fmt.Sprint("text ", n)}}) != nil {
			t.Fatal("fixture")
		}
		name := "kept-" + big.ID[:12] + "-" + other[:12] + ".json"
		at := time.Unix(int64(1000+n), 0)
		if os.Chtimes(filepath.Join(p.macDir, name), at, at) != nil {
			t.Fatal("fixture")
		}
		return name
	}
	var names []string
	for n := 0; n < maxKeptFiles+5; n++ {
		names = append(names, add(n))
	}
	p.mac.tidyKept(nil)
	for n, name := range names {
		file, err := p.mac.openKept(name)
		if err != nil || file.Items[0].Text != fmt.Sprint("text ", n) || (len(file.Desks) == 0) != (n < 5) {
			t.Fatal(n, err, len(file.Desks))
		}
	}
	if shown := p.mac.keptNames(); len(shown) != maxKeptFiles || shown[0] != names[0] {
		t.Fatal("the oldest is not shown first")
	}
	for _, name := range names {
		os.Rename(filepath.Join(p.macDir, name), filepath.Join(p.macDir, putAway(name)))
	}
	p.mac.tidyKept(names[:1])
	for n, name := range names {
		if p.mac.knowsKept(name) != (n == 0 || n >= 5) {
			t.Fatal("wrong file removed", n)
		}
	}
}

// Text the reader's page had to cut reaches the Mac once.
func TestTextLeftOutOnTheReaderReachesTheMac(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	ask := func(body string) int {
		return call(p.reader, "POST", "/v2/kept", p.reader.write, []byte(body)).Code
	}
	long := strings.Repeat("m", maxNote)
	if code := ask(`{"day":"2024-01-01","text":"` + long + `"}`); code != 204 {
		t.Fatal(code)
	}
	for _, bad := range []string{`{"day":"x","text":"a"}`, `{"day":"2024-01-01","text":""}`, `{"day":"2024-01-01","text":"` + long + `m"}`, `{`} {
		if code := ask(bad); code != 422 {
			t.Fatal(bad[:3], code)
		}
	}
	if w := newAnswer(func(w http.ResponseWriter) { p.reader.serveKept(w, p.reader.keptNames()[0]) }); w.Code != 204 {
		t.Fatal("not put away here", w.Code)
	}
	p.meet()
	names := p.mac.keptNames()
	if len(names) != 1 {
		t.Fatal(names)
	}
	if items, err := p.mac.readKept(names[0]); err != nil || items[0].Text != long {
		t.Fatal(err)
	}
	// Once put away there, it stays away.
	if w := newAnswer(func(w http.ResponseWriter) { p.mac.serveKept(w, names[0]) }); w.Code != 204 {
		t.Fatal(w.Code)
	}
	p.put(p.reader, set("pet", "owl"))
	p.meet()
	p.restartTwin()
	p.put(p.reader, set("pet", "cat"))
	p.meet()
	if len(p.mac.keptNames()) != 0 || len(p.reader.keptNames()) != 0 {
		t.Fatal("came back")
	}
	raw, _ := os.ReadFile(filepath.Join(p.rDir, putAway(names[0])))
	if bytes.Contains(raw, []byte("here")) {
		t.Fatal("sent again each time")
	}
}

func TestADraftRemembersItsNote(t *testing.T) {
	draft := func(was any) json.RawMessage {
		plan := map[string]any{"day": "2024-01-01", "notes": "mine", "tasks": []string{"", "", "", ""}}
		if was != nil {
			plan["was"] = was
		}
		return encoded(map[string]any{"plan": plan})
	}
	for _, c := range []struct {
		was any
		ok  bool
	}{{nil, true}, {"theirs", true}, {strings.Repeat("a", 1501), false}, {5, false}} {
		if validDrafts(draft(c.was)) != c.ok {
			t.Fatal(c.was)
		}
	}
}

func eventually(t *testing.T, within time.Duration, what string, done func() bool) time.Duration {
	t.Helper()
	started := time.Now()
	for !done() {
		if time.Since(started) > within {
			t.Fatal(what, "took more than", within)
		}
		time.Sleep(5 * time.Millisecond)
	}
	return time.Since(started)
}

func (p *syncPair) has(a *app, text string) func() bool {
	return func() bool { return strings.Contains(string(p.desk(a).State), text) }
}

// The Mac was away for hours and is back, with the desk on the reader's screen.
func TestTheMacIsFoundSoonAfterItIsBack(t *testing.T) {
	away := 0 * time.Second
	if text := os.Getenv("SYNC_AWAY"); text != "" {
		away, _ = time.ParseDuration(text)
	}
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.twin.shown = func() bool { return true }
	p.stopHub()
	p.twin.link.CloseIdleConnections()
	if away == 0 {
		p.twin.misses.Store(500)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	time.Sleep(max(away, 2500*time.Millisecond))
	p.restartHub()
	edit(t, p.mac, set("pet", "owl"))
	back := eventually(t, 15*time.Second, "finding the Mac", p.has(p.reader, `"owl"`))
	edit(t, p.mac, set("pet", "rabbit"))
	next := eventually(t, 2*time.Second, "the next edit", p.has(p.reader, `"rabbit"`))
	t.Logf("away %v: back after %v, then %v", away, back, next)
}

// An edit made while an attempt hangs starts a new one at once.
func TestAnEditDoesNotWaitForAHangingAttempt(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	hole, err := net.Listen("tcp4", "127.0.0.1:0") // accepts and never answers
	if err != nil {
		t.Fatal(err)
	}
	defer hole.Close()
	good := p.address
	if saveAddresses(p.readerPeer.home, []string{hole.Addr().String()}) != nil {
		t.Fatal("fixture")
	}
	p.twin.link.CloseIdleConnections()
	p.twin.misses.Store(500)
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	time.Sleep(1500 * time.Millisecond)
	if saveAddresses(p.readerPeer.home, []string{good}) != nil {
		t.Fatal("fixture")
	}
	edit(t, p.reader, set("pet", "owl"))
	eventually(t, 2*time.Second, "the edit", p.has(p.mac, `"owl"`))
}

// Opening the desk on the reader ends the long waits.
func TestOpeningTheDeskLooksForTheMac(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	if p.reader.onScreen() {
		t.Fatal("no page is open")
	}
	done := make(chan bool)
	go func() { done <- p.twin.pause(context.Background(), time.Now(), time.Minute, p.twin.shown()) }()
	time.Sleep(20 * time.Millisecond)
	p.reader.look()
	select {
	case again := <-done:
		if !again || !p.twin.shown() {
			t.Fatal("kept the long waits")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("went on waiting")
	}
	old := time.Now().Add(-41 * time.Second)
	p.reader.looked.Store(&old)
	if p.reader.onScreen() {
		t.Fatal("a closed page still counts")
	}
}

// Sync now runs a whole exchange while a request is held, on either device.
func TestSyncNowAnswersWithinSeconds(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.mac.syncNow, p.reader.syncNow = p.hub.now.ask, p.twin.sync.ask
	p.mac.peerStatus, p.reader.peerStatus = p.hub.status.get, p.twin.status.get
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { p.twin.run(ctx); close(done) }()
	defer func() { stop(); <-done }()
	ask := func(a *app, body string) (state string, last int64, ok bool, took time.Duration) {
		t.Helper()
		started := time.Now()
		w := newAnswer(func(w http.ResponseWriter) {
			r, _ := http.NewRequest("POST", "/v2/peer", nil)
			a.servePeer(w, r, body == "now")
		})
		var got struct {
			Peer string
			Last int64
			Done bool
		}
		if json.Unmarshal(w.Body.Bytes(), &got) != nil {
			t.Fatal(w.Body.String())
		}
		return got.Peer, got.Last, got.Done, time.Since(started)
	}
	p.reaches(p.twin.status, "connected")
	for _, a := range []*app{p.mac, p.reader, p.reader, p.mac} {
		p.waiting()
		p.hub.mu.Lock()
		before := p.hub.turn
		p.hub.mu.Unlock()
		state, last, ok, took := ask(a, "now")
		p.hub.mu.Lock()
		after := p.hub.turn
		p.hub.mu.Unlock()
		if state != "connected" || !ok || took > 2*time.Second || time.Now().Unix()-last > 2 || after == before {
			t.Fatal(state, last, ok, took, before, after)
		}
	}
	// Long after the Mac went, and with nothing else to start an attempt.
	p.stopHub()
	p.reaches(p.twin.status, "away")
	p.twin.misses.Store(100)
	state, last, ok, took := ask(p.reader, "now")
	if state != "away" || ok || last == 0 || took > 5*time.Second {
		t.Fatal(state, last, ok, took)
	}
	p.restartHub()
	if state, _, ok, took = ask(p.reader, "now"); state != "connected" || !ok {
		t.Fatal(state, ok, took)
	}
	// Without a pairing there is nothing to try.
	p.mac.syncNow, p.mac.peerStatus = nil, nil
	if state, last, ok, _ = ask(p.mac, "now"); state != "" || last != 0 || ok {
		t.Fatal(state, last, ok)
	}
}

func TestPlanDraftPriorityBase(t *testing.T) {
	plan := fields{"day": encoded("2026-12-23"), "notes": encoded("draft"), "tasks": encoded([]string{"A", "B", "C", "D"})}
	for _, tasks := range [][]string{{"a", "b", "c", "d"}, {"missing"}, {"", "", "", strings.Repeat("x", 57)}} {
		plan["wasTasks"] = encoded(tasks)
		if validDrafts(encoded(map[string]fields{"plan": plan})) != (tasks[0] == "a") {
			t.Fatal(tasks)
		}
	}
}

func TestKeepDisplacedPriority(t *testing.T) {
	a := liveApp(t)
	body := []byte(`{"kind":"priority","day":"2026-12-24","text":"Earlier plan"}`)
	if w := call(a, "POST", "/v2/kept", a.write, body); w.Code != 204 {
		t.Fatal(w.Code)
	}
	items, err := a.readKept(a.keptNames()[0])
	if err != nil || len(items) != 1 || items[0].Kind != "priority" || items[0].Text != "Earlier plan" {
		t.Fatal(items, err)
	}
}

func checkPriorityRecovery(t *testing.T, a *app, day, text string) {
	t.Helper()
	for _, name := range a.keptFiles("kept-") {
		items, err := a.readKept(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			if item == (leftover{Kind: "priority", Day: day, Text: text}) {
				return
			}
		}
	}
	t.Fatalf("missing %q for %s in recovery", text, day)
}

func TestReviewPairOvernight(t *testing.T) {
	const day = "2024-01-02"
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.put(p.mac, planFor(day, "Read"))
	p.put(p.reader, planFor(day, "Write"))
	p.put(p.mac, rollTo(day))
	expect(t, p.meet().State, map[string]string{"tasks": `["Write","","",""]`})
	for _, a := range []*app{p.mac, p.reader} {
		checkPriorityRecovery(t, a, day, "Read")
	}
}

func TestReviewPair(t *testing.T) {
	const day = "2024-01-02"
	for rolls := 0; rolls < 4; rolls++ {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.meet()
		p.put(p.mac, planFor(day, "Read"))
		p.put(p.reader, planFor(day, "Write"))
		p.put(p.mac, fields{"kind": encoded("PlanTomorrow"), "value": json.RawMessage(`{"date":"2024-01-02","tasks":["Read","Gym","",""]}`)})
		if rolls&1 != 0 {
			p.put(p.mac, rollTo(day))
		}
		if rolls&2 != 0 {
			p.put(p.reader, rollTo(day))
		}
		got := p.meet()
		if rolls == 0 {
			expect(t, got.State, map[string]string{"tomorrow": `{"date":"2024-01-02","tasks":["Write","Gym","",""]}`})
		} else {
			expect(t, got.State, map[string]string{"tasks": `["Write","Gym","",""]`})
		}
		if p.meet().ID != got.ID {
			t.Fatal("second meeting changed the result")
		}
	}
}
