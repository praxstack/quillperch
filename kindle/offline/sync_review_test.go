package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func note(text string) fields {
	return fields{"kind": encoded("SaveNote"), "name": encoded("2024-01-01"), "value": encoded(text)}
}

func tickAt(end int64) fields {
	return fields{"kind": encoded("SampleClock"), "value": encoded(end)}
}

// put edits a desk without the checks on today's clock and lets sync see it.
func (p *syncPair) put(a *app, ops ...fields) {
	p.t.Helper()
	if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
		next, ok := applyEdits(state, ops)
		if !ok {
			return nil, errEdit
		}
		return next, nil
	}); err != nil {
		p.t.Fatal(err, string(encoded(ops)))
	}
	if a == p.mac {
		p.hub.s.observe()
	} else {
		p.twin.s.observe()
	}
	time.Sleep(2 * time.Millisecond)
}

func (p *syncPair) lose() {
	p.t.Helper()
	p.twin.loseReply = func() bool { return true }
	if p.twin.round(context.Background()) == nil {
		p.t.Fatal("the answer was not lost")
	}
	p.twin.loseReply = nil
}

func TestLongNotesAreKeptAndShownOnBoth(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	mac, reader := "Mac "+strings.Repeat("m", 1400), "Reader "+strings.Repeat("r", 1400)
	p.put(p.mac, note(mac))
	p.put(p.reader, note(reader))
	desk := string(p.meet().State)
	if !strings.Contains(desk, reader) {
		t.Fatal("the newest note was shortened")
	}
	for _, a := range []*app{p.mac, p.reader} {
		body := call(a, "POST", "/v2/kept", a.write, nil)
		var shown struct {
			Kept []struct {
				Name  string
				Items []leftover
			}
			PairDays int
		}
		if call(a, "POST", "/v2/kept", "wrong", nil).Code != 403 {
			t.Fatal("answered without the page's key")
		}
		if json.Unmarshal(body.Body.Bytes(), &shown) != nil || len(shown.Kept) != 1 || len(shown.Kept[0].Items) != 1 || shown.PairDays != -1 {
			t.Fatal(body.Body.String())
		}
		if got := shown.Kept[0].Items[0]; got.Kind != "note" || got.Day != "2024-01-01" || got.Text != mac {
			t.Fatal(got)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(p.macDir, p.mac.keptNames()[0]))
	if !strings.Contains(string(raw), mac) || !strings.Contains(string(raw), reader) {
		t.Fatal("both desks were not kept")
	}
	// Putting it away hides it for good and deletes nothing.
	name := p.reader.keptNames()[0]
	if w := newAnswer(func(w http.ResponseWriter) { p.reader.serveKept(w, name) }); w.Code != 204 {
		t.Fatal(w.Code)
	}
	p.meet()
	if err := p.twin.round(context.Background()); err != nil || len(p.reader.keptNames()) != 0 {
		t.Fatal("came back", err)
	}
	if _, err := os.Stat(filepath.Join(p.rDir, putAway(name))); err != nil {
		t.Fatal("deleted", err)
	}
	for _, bad := range []string{"../state.A", "state.A", name} {
		if w := newAnswer(func(w http.ResponseWriter) { p.reader.serveKept(w, bad) }); w.Code != 422 {
			t.Fatal("moved", bad)
		}
	}
	// The same when the note grew while the Mac's answer was on its way.
	p.put(p.mac, fields{"kind": encoded("SaveNote"), "name": encoded("2024-01-02"), "value": encoded(mac)})
	p.twin.loseReply = func() bool {
		p.put(p.reader, fields{"kind": encoded("SaveNote"), "name": encoded("2024-01-02"), "value": encoded(reader)})
		return false
	}
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.twin.loseReply = nil
	p.put(p.reader, set("pet", "owl"))
	if desk = string(p.meet().State); strings.Count(desk, reader) != 2 || len(p.reader.keptNames()) != 1 || len(p.mac.keptNames()) != 2 {
		t.Fatal("dropped while the answer was on its way", p.reader.keptNames(), p.mac.keptNames())
	}
}

func TestFullListsReportEveryRowLeftOut(t *testing.T) {
	picture := func(n int) fields { return fields{"kind": encoded("AddWallpaper"), "value": pictureRow(n)} }
	quote := func(n int) fields { return fields{"kind": encoded("AddQuote"), "value": quoteRow(n)} }
	var m fields
	deskDecode(newDesk(mergeDay), &m)
	quotes, pictures := []json.RawMessage{}, []json.RawMessage{}
	for i := 1; i <= 199; i++ {
		quotes = append(quotes, quoteRow(i))
	}
	for i := 1; i <= 23; i++ {
		pictures = append(pictures, pictureRow(i))
	}
	m["myQuotes"], m["wallpapers"] = encoded(quotes), encoded(pictures)
	base := encoded(m)
	mine := deskWith(t, base, quote(500), picture(500))
	theirs := deskWith(t, base, quote(600), picture(600))
	for _, side := range []struct {
		a, b       int64
		kept, left int
	}{{2, 1, 500, 600}, {1, 2, 600, 500}} {
		got := mergeDesks(base, mine, theirs, at(side.a), at(side.b))
		state := string(got.State)
		if !validDesk(got.State) || strings.Count(state, `"text":"Quote`) != 200 || strings.Count(state, `"name":"Picture`) != 24 {
			t.Fatal("not filled up to the limit")
		}
		for i := 1; i <= 23; i++ {
			if !strings.Contains(state, fmt.Sprintf(`"Quote %d"`, i)) || !strings.Contains(state, fmt.Sprintf(`"Picture %d"`, i)) {
				t.Fatal("dropped a row both sides had")
			}
		}
		want := []leftover{{Kind: "wallpaper", Text: fmt.Sprint("Picture ", side.left)}, {Kind: "quote", Text: fmt.Sprint("Quote ", side.left)}}
		if !slices.Equal(got.Left, want) || !strings.Contains(state, fmt.Sprintf(`"Quote %d"`, side.kept)) {
			t.Fatal(got.Left)
		}
	}
	// The picture on show stays, even when it came from the older side.
	shown := deskWith(t, theirs, set("wallpaper", rowID(pictureRow(600))))
	got := mergeDesks(base, mine, shown, at(2), at(1))
	if !strings.Contains(string(got.State), `"Picture 600"`) || got.Left[0].Text != "Picture 500" {
		t.Fatal("removed the picture on show", got.Left)
	}
	if fit := mergeDesks(base, mine, deskWith(t, base, set("pet", "owl")), at(2), at(1)); len(fit.Left) != 0 {
		t.Fatal("reported a full list that fits")
	}
}

func TestTimerRunningOutLosesToAnyOtherChange(t *testing.T) {
	end := mergeDay.UnixMilli()
	running := deskWith(t, newDesk(mergeDay), timerOp("Start", end, 1500, 25, true, ""))
	ranOut := deskWith(t, running, tickAt(end), timerOp("Finish", 0, 0, 25, false, "2024-01-01"))
	fresh := deskWith(t, running, timerOp("Reset", 0, 3000, 50, true, ""), timerOp("Start", end+9000000, 3000, 50, true, ""))
	paused := deskWith(t, running, timerOp("Pause", 0, 600, 25, true, ""))
	for _, times := range [][2]int64{{1, 2}, {2, 1}} {
		expect(t, merge3(running, ranOut, fresh, times[0], times[1]), map[string]string{"end": fmt.Sprint(end + 9000000), "duration": "50", "history": `{"2024-01-01":25}`})
		expect(t, merge3(running, fresh, ranOut, times[0], times[1]), map[string]string{"end": fmt.Sprint(end + 9000000)})
		expect(t, merge3(running, ranOut, paused, times[0], times[1]), map[string]string{"left": "600"})
	}
}

func TestEachPartHasItsOwnTime(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.put(p.mac, set("theme", "press"))
	p.put(p.reader, set("theme", "quiet"), fields{"kind": encoded("SetPriority"), "index": encoded(0), "value": encoded("Reader"), "day": encoded("2024-01-01")})
	p.put(p.mac, set("pet", "owl"), fields{"kind": encoded("SetPriority"), "index": encoded(1), "value": encoded("Mac"), "day": encoded("2024-01-01")})
	// The times survive a restart of either device.
	p.hub.s.remember()
	p.twin.s.remember()
	p.restartHub()
	p.restartTwin()
	expect(t, p.meet().State, map[string]string{"theme": `"quiet"`, "pet": `"owl"`, "tasks": `["Reader","Mac","",""]`})
	// Taking in the other desk is not an edit.
	_, before, _ := p.twin.s.observe()
	_, after, _ := p.hub.s.observe()
	if after.at("theme") != before.at("theme") || after.at("pet") <= after.at("theme") || before.at("pet") != after.at("pet") {
		t.Fatal("a sync save was timed as an edit", before.Ms, after.Ms)
	}
}

func TestTimesFollowTheOtherClock(t *testing.T) {
	for _, off := range []int64{30000, -30000} {
		for _, wait := range []bool{false, true} {
			p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
			p.meet()
			p.twin.now = func() int64 { return time.Now().UnixMilli() + off }
			stamp := func(s *syncState, unit string, ms int64) {
				s.editMu.Lock()
				s.log.Edits.Ms[unit] = ms
				s.editMu.Unlock()
			}
			// The reader changed the theme 2 s before the Mac did. Its own clock
			// says otherwise, or says it was far longer ago.
			now := time.Now().UnixMilli()
			p.put(p.mac, set("theme", "press"), set("pet", "owl"))
			p.put(p.reader, set("theme", "quiet"), set("pet", "rabbit"))
			stamp(p.hub.s, "theme", now-3000)
			stamp(p.twin.s, "theme", now-5000+off)
			stamp(p.hub.s, "pet", now-5000)
			stamp(p.twin.s, "pet", now-3000+off)
			expect(t, p.meet().State, map[string]string{"theme": `"press"`, "pet": `"rabbit"`})
			_, times, _ := p.hub.s.observe()
			if d := times.at("pet") - (now - 3000); d < -500 || d > 500 {
				t.Fatal("the reader's time was not translated", off, d)
			}
			// And the way back, both for a quick answer and for one that waited.
			if wait {
				p.twin.status.set("connected")
			}
			p.twin.loseReply = func() bool {
				p.put(p.reader, set("theme", "clean"))
				stamp(p.twin.s, "theme", time.Now().UnixMilli()-4000+off)
				return false
			}
			done := make(chan error)
			go func() { done <- p.twin.round(context.Background()) }()
			if wait {
				p.waiting()
			}
			p.put(p.mac, set("theme", "pixel"))
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			// The reader changed meanwhile, so it sends that first.
			made := time.Now().UnixMilli()
			expect(t, p.meet().State, map[string]string{"theme": `"pixel"`})
			_, times, _ = p.twin.s.observe()
			if d := times.at("theme") - off - made; d < -500 || d > 500 {
				t.Fatal("the Mac's time was not translated", off, d)
			}
			p.stopHub()
		}
	}
	if skewed(999) != 0 || skewed(-999) != 0 || skewed(1000) != 1000 || skewed(-1000) != -1000 {
		t.Fatal("transit time was taken for a clock difference")
	}
}

// waiting returns once a request of the reader is held open.
func (p *syncPair) waiting() {
	p.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		p.hub.mu.Lock()
		n := p.hub.waiting
		p.hub.mu.Unlock()
		if n > 0 {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatal("no request is waiting")
		}
	}
}

func TestLateSessionDoesNotTakeOver(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	late := syncRequest{Session: strings.Repeat("a", 32), Began: p.twin.began - 60000, Turn: 1, Now: time.Now().UnixMilli(),
		ID: p.desk(p.reader).ID, State: p.desk(p.reader).State}
	ask := func() int {
		_, code, err := p.twin.fetch(context.Background(), "POST", "/v2/sync", encoded(late), syncBody)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	if code := ask(); code != http.StatusGone {
		t.Fatal("a late session took over", code)
	}
	if err := p.twin.round(context.Background()); err != nil {
		t.Fatal("the live session was pushed out", err)
	}
	// Nobody has been heard for a while: an older session may begin.
	p.hub.heard = time.Now().Add(-time.Minute)
	if code := ask(); code != 200 {
		t.Fatal("refused with nobody else there", code)
	}
	// The reader was pushed out. It must come back by itself.
	old := p.twin.session
	if p.twin.round(context.Background()) == nil || p.twin.session == old || p.twin.turn != 0 {
		t.Fatal("no fresh session after 410")
	}
	time.Sleep(2 * time.Millisecond)
	p.meet()
}

func TestUnreadableCalendarIsNotAbsence(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	feed := []byte(agendaDoc(deskNow().Unix()))
	if err := acceptAgenda(p.macDir, feed); err != nil {
		t.Fatal(err)
	}
	p.meet()
	held := func() bool { _, err := loadAgenda(p.rDir); return err == nil }
	if !held() {
		t.Fatal("fixture")
	}
	for _, breakIt := range []func(){
		func() { os.WriteFile(agendaPath(p.macDir), []byte("{"), 0600) },
		func() { os.Chmod(agendaPath(p.macDir), 0) },
	} {
		breakIt()
		if agendaDigest(p.macDir) != agendaUnread {
			t.Fatal("a read error looks like no calendar")
		}
		if err := p.twin.round(context.Background()); err != nil || !held() {
			t.Fatal("deleted the good copy", err)
		}
	}
	// Neither side can read its copy. That is no reason to answer at once.
	os.Remove(agendaPath(p.macDir))
	if err := p.twin.round(context.Background()); err != nil || held() {
		t.Fatal("the copy stayed after sharing ended", err)
	}
	// A copy the reader refuses is not fetched again in a tight loop.
	if acceptAgenda(p.rDir, []byte(agendaDoc(deskNow().Unix()+100))) != nil || acceptAgenda(p.macDir, feed) != nil {
		t.Fatal("fixture")
	}
	if err := p.twin.round(context.Background()); err != nil || p.twin.refused == "" {
		t.Fatal("not refused", err)
	}
	p.hub.wait = 300 * time.Millisecond
	p.twin.status.set("connected")
	started := time.Now()
	if err := p.twin.round(context.Background()); err != nil || time.Since(started) < 250*time.Millisecond {
		t.Fatal("asked again at once", err)
	}
}

func TestReplaceFileReportsAFolderThatCannotBeSynced(t *testing.T) {
	dir := privateRoot(t)
	path := filepath.Join(dir, "x")
	if replaceFile(path, []byte("1")) != nil {
		t.Fatal("fixture")
	}
	os.Chmod(dir, 0300) // files can be made here, but the folder cannot be opened
	defer os.Chmod(dir, 0700)
	if replaceFile(path, []byte("2")) == nil {
		t.Fatal("an unsynced folder was reported as saved")
	}
}

func TestUndoAfterTwoLostAnswersStays(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.put(p.reader, set("pet", "owl"))
	p.lose()
	expect(t, p.desk(p.mac).State, map[string]string{"pet": `"owl"`})
	p.put(p.mac, set("pet", "cat"))
	p.lose()
	p.lose()
	expect(t, p.meet().State, map[string]string{"pet": `"cat"`})
}

func TestUnpairingEndsWaitingRequests(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	p.twin.status.set("connected")
	done := make(chan error)
	go func() { done <- p.twin.round(context.Background()) }()
	p.waiting()
	if err := os.WriteFile(filepath.Join(p.macPeer.home, "revoked"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	p.put(p.mac, set("pet", "owl"))
	if err := <-done; err == nil {
		t.Fatal("answered after unpairing")
	}
	expect(t, p.desk(p.reader).State, map[string]string{"pet": `"cat"`})
	// The check is made for each request, not only for a new connection.
	if _, code, err := p.twin.fetch(context.Background(), "GET", "/v2/sync/agenda", nil, 1000); err == nil && code != 403 {
		t.Fatal("served after unpairing", code)
	}
	os.Remove(filepath.Join(p.macPeer.home, "revoked"))
	// The reader is unpaired while the answer is on its way.
	p.twin.loseReply = func() bool {
		return forgetPeer(p.readerPeer.home) != nil
	}
	if p.twin.round(context.Background()) == nil {
		t.Fatal("round after unpairing")
	}
	expect(t, p.desk(p.reader).State, map[string]string{"pet": `"cat"`})
}

func TestRevocationIsCheckedOnAnOpenConnection(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	dials := 0
	dial := p.twin.link.DialTLSContext
	p.twin.link.DialTLSContext = func(ctx context.Context, a, b string) (net.Conn, error) { dials++; return dial(ctx, a, b) }
	if _, code, err := p.twin.fetch(context.Background(), "GET", "/v2/sync/agenda", nil, 1000); err != nil || code != 404 {
		t.Fatal(code, err)
	}
	os.WriteFile(filepath.Join(p.macPeer.home, "revoked"), nil, 0600)
	if _, code, err := p.twin.fetch(context.Background(), "GET", "/v2/sync/agenda", nil, 1000); err != nil || code != 403 || dials != 0 {
		t.Fatal("an open connection outlived the pairing", code, err, dials)
	}
}

func TestMinutesOfAFreshTimerCount(t *testing.T) {
	end := mergeDay.UnixMilli()
	finish := timerOp("Finish", 0, 0, 25, false, "2024-01-01")
	for _, watched := range []bool{true, false} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.put(p.mac, timerOp("Start", end, 1500, 25, true, ""))
		p.meet()
		p.put(p.mac, tickAt(end), finish)
		if watched {
			p.put(p.reader, timerOp("Reset", 0, 1500, 25, true, ""))
			p.put(p.reader, timerOp("Start", end+1000, 1500, 25, true, ""))
			p.put(p.reader, tickAt(end+1000), finish)
		} else {
			// The same timer on both.
			p.put(p.reader, tickAt(end), finish)
		}
		want := map[string]string{"history": `{"2024-01-01":25}`, "count": "1"}
		if watched {
			want = map[string]string{"history": `{"2024-01-01":50}`, "count": "2"}
		}
		expect(t, p.meet().State, want)
	}
}

func TestTwoTimersWithEqualResultsBothCount(t *testing.T) {
	end := mergeDay.UnixMilli()
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	for i, a := range []*app{p.mac, p.reader} {
		p.put(a, timerOp("Start", end+int64(i), 1500, 25, true, ""))
		p.put(a, tickAt(end+int64(i)), timerOp("Finish", 0, 0, 25, false, "2024-01-01"))
	}
	want := map[string]string{"history": `{"2024-01-01":50}`, "count": "2"}
	p.lose()
	p.lose()
	expect(t, p.meet().State, want)
	expect(t, p.meet().State, want)
}

func TestOlderDeskFilesPutBackDeleteNothing(t *testing.T) {
	for _, later := range []int{0, 5} {
		p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
		p.put(p.mac, set("pet", "owl"))
		p.meet()
		copies := map[string][]byte{}
		for _, slot := range []string{"state.A", "state.B"} {
			copies[slot], _ = os.ReadFile(filepath.Join(p.macDir, slot))
		}
		p.put(p.mac, fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(1)})
		p.meet()
		p.stopHub()
		for slot, data := range copies {
			os.WriteFile(filepath.Join(p.macDir, slot), data, 0600)
		}
		p.mac = openDesk(t, p.macDir, nil)
		for i := 0; i < later; i++ {
			edit(t, p.mac, set("quoteStep", i+1)) // as many saves as were lost, and more
		}
		p.startHub()
		var m fields
		deskDecode(p.meet().State, &m)
		if len(rowsOf(m["events"])) != 1 {
			t.Fatal("the event was deleted on both")
		}
	}
}

func TestExpiredPairingSaysSo(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	if left := time.Until(p.macPeer.expires); left < 364*24*time.Hour || left > 367*24*time.Hour {
		t.Fatal("expiry not read", left)
	}
	p.meet()
	days := func(left time.Duration) string {
		p.mac.pairEnds = time.Now().Add(left)
		return newAnswer(func(w http.ResponseWriter) { p.mac.serveKept(w, "") }).Body.String()
	}
	if got := days(29*24*time.Hour + time.Hour); !strings.Contains(got, `"pairDays":29`) {
		t.Fatal(got)
	}
	if got := days(31 * 24 * time.Hour); !strings.Contains(got, `"pairDays":-1`) {
		t.Fatal(got)
	}
	p.readerPeer.expires = time.Now().Add(-time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go p.twin.run(ctx)
	p.reaches(p.twin.status, "pair")
	p.macPeer.expires = p.readerPeer.expires
	go p.hub.listen(ctx, func() []string { return nil })
	p.reaches(p.hub.status, "pair")
}

func (p *syncPair) reaches(s *syncStatus, want string) {
	p.t.Helper()
	for deadline := time.Now().Add(8 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		if state, _ := s.get(); state == want {
			return
		} else if time.Now().After(deadline) {
			p.t.Fatal("state is", state, "not", want)
		}
	}
}

func freePort(t *testing.T) string {
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}

// The desk's own watcher looks at a save while an exchange names it. The link
// must name that save whole. A blank or mixed one is distrusted later, and the
// two desks would meet as strangers.
func TestLinkNamesAWholeSaveWhileWatched(t *testing.T) {
	macPeer, _ := pairFixture(t)
	a := openDesk(t, filepath.Join(privateRoot(t), "mac"), newDesk(time.Now()))
	edit(t, a, set("pet", "owl"))
	r, err := a.current()
	if err != nil {
		t.Fatal(err)
	}
	want := r.Receipts[len(r.Receipts)-1].Digest
	s := openSync(a, macPeer)
	if _, _, err := s.observe(); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var work sync.WaitGroup
	work.Add(1)
	go func() {
		defer work.Done()
		for {
			select {
			case <-stop:
				return
			default:
				_, _, _ = s.observe()
			}
		}
	}()
	defer work.Wait()
	defer close(stop)
	for n := uint64(1); n <= 200; n++ {
		s.mu.Lock()
		err := s.move(syncLink{Peer: s.peer, Own: r.LineageID, N: n})
		link := s.file.Link
		s.mu.Unlock()
		if err != nil {
			t.Fatal(err)
		}
		if link.Seq != r.Sequence || link.Digest != want {
			t.Fatalf("try %d names save %d %q, not %d %q", n, link.Seq, link.Digest, r.Sequence, want)
		}
	}
}

// The whole path as the programs run it, from start to stop.
func TestBothSidesStartMeetAndStop(t *testing.T) {
	macPeer, readerPeer := pairFixture(t)
	mac := openDesk(t, filepath.Join(privateRoot(t), "mac"), newDesk(time.Now()))
	reader := openDesk(t, filepath.Join(privateRoot(t), "reader"), newDesk(time.Now()))
	address := freePort(t)
	if err := saveAddresses(readerPeer.home, []string{address}); err != nil {
		t.Fatal(err)
	}
	stopMac := mac.startSync(macPeer.home, address)
	stopReader := reader.startSync(readerPeer.home, "")
	shows := func(a *app, text string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if r, err := a.current(); err == nil && strings.Contains(string(r.State), text) {
				return
			} else if time.Now().After(deadline) {
				t.Fatal("never arrived", text)
			}
		}
	}
	edit(t, reader, set("pet", "owl"))
	shows(mac, `"owl"`)
	edit(t, mac, set("theme", "press"))
	shows(reader, `"press"`)
	if state, last := mac.peerStatus(); state != "connected" || last == 0 || mac.pairEnds.IsZero() || reader.pairEnds.IsZero() {
		t.Fatal(state, last)
	}
	// One host cannot take every connection.
	var open []net.Conn
	refused := 0
	for i := 0; i < 12; i++ {
		conn, err := net.Dial("tcp4", address)
		if err != nil {
			t.Fatal(err)
		}
		open = append(open, conn)
		conn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
		if _, err = conn.Read(make([]byte, 1)); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			refused++
		}
	}
	for _, conn := range open {
		conn.Close()
	}
	if refused < 6 {
		t.Fatal("connections are not capped", refused)
	}
	edit(t, mac, set("theme", "clean"))
	shows(reader, `"clean"`)
	stopMac()
	stopReader()
	for _, a := range []*app{mac, reader} {
		var log editLog
		raw, _ := os.ReadFile(filepath.Join(a.dir, "edited.json"))
		r, _ := a.current()
		if json.Unmarshal(raw, &log) != nil || log.Desk.ID != shared(r.State).ID {
			t.Fatal("edit times were not saved on closing")
		}
	}
	if conn, err := net.Dial("tcp4", address); err == nil {
		conn.Close()
		t.Fatal("still listening")
	}
	empty := openDesk(t, filepath.Join(privateRoot(t), "alone"), newDesk(time.Now()))
	empty.startSync(privateRoot(t), "")()
	if state, _ := empty.peerStatus(); state != "pair" {
		t.Fatal(state)
	}
}

func TestConnectionCap(t *testing.T) {
	h := &hub{}
	var all []*cappedConn
	knock := func(host string) (net.Conn, bool) {
		near, far := net.Pipe()
		t.Cleanup(func() { near.Close(); far.Close() })
		all = append(all, &cappedConn{near, host, h})
		return far, h.admit(all[len(all)-1])
	}
	first, _ := knock("host0")
	for i := 1; i < maxConns; i++ {
		if _, ok := knock(fmt.Sprint("host", i/maxHostConns)); !ok {
			t.Fatal("refused too early", i)
		}
	}
	if _, ok := knock("host1"); ok {
		t.Fatal("no cap for one address")
	}
	// Everyone else still gets in, and the oldest stranger goes.
	if _, ok := knock("reader"); !ok || len(h.knocks) != maxConns {
		t.Fatal("strangers shut the reader out", len(h.knocks))
	}
	_ = first.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := first.Read(make([]byte, 1)); err != io.EOF {
		t.Fatal("the oldest connection stayed open", err)
	}
	all[6].Close()
	if _, ok := knock("host1"); !ok {
		t.Fatal("a closed connection still counts")
	}
}

func TestThePairedReaderIsNotCounted(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.stopHub()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := p.hub.server()
	go server.ServeTLS(cappedListener{ln, p.hub}, "", "")
	defer server.Close()
	if saveAddresses(p.readerPeer.home, []string{ln.Addr().String()}) != nil {
		t.Fatal("fixture")
	}
	p.meet()
	stranger, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer stranger.Close()
	for end := time.Now().Add(2 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		p.hub.mu.Lock()
		n := len(p.hub.knocks)
		p.hub.mu.Unlock()
		if n == 1 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("open strangers:", n)
		}
	}
}

func TestWakingUpEndsAWait(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	woke := func(date, awake time.Duration, moved bool) bool {
		n := 0
		p.readerPeer.asked.Store(7)
		p.twin.now = func() int64 { return int64(n) * date.Milliseconds() }
		p.twin.awake = func() time.Duration { return time.Duration(n) * awake }
		p.twin.network = func() string {
			n++
			if moved && n > 1 {
				return "other"
			}
			return "home"
		}
		p.twin.tick = time.Millisecond
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { p.twin.noticeSleep(ctx); close(done) }()
		time.Sleep(60 * time.Millisecond)
		cancel()
		<-done
		select {
		case <-p.twin.wake:
			if p.readerPeer.asked.Load() != 0 {
				t.Fatal("a new search still has to wait")
			}
			return true
		default:
			if p.readerPeer.asked.Load() != 7 {
				t.Fatal("a new search was allowed for no reason")
			}
			return false
		}
	}
	if woke(5*time.Second, 5*time.Second, false) {
		t.Fatal("woke without sleeping")
	}
	if !woke(20*time.Second, 5*time.Second, false) {
		t.Fatal("sleep was not noticed")
	}
	if !woke(5*time.Second, 5*time.Second, true) {
		t.Fatal("a new network was not noticed")
	}
	p.twin.wake <- struct{}{}
	if started := time.Now(); !p.twin.pause(context.Background(), started, time.Minute, false) || time.Since(started) > time.Second {
		t.Fatal("a long pause went on after waking up")
	}
	// It also ends a request that is being held.
	p.twin.now = func() int64 { return time.Now().UnixMilli() }
	p.meet()
	p.twin.status.set("connected")
	done := make(chan error)
	go func() { done <- p.twin.round(context.Background()) }()
	p.waiting()
	p.twin.wake <- struct{}{}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("no new connection")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("kept waiting on a dead connection")
	}
}

func TestIdleTraffic(t *testing.T) {
	if polls := time.Hour / syncWait; polls > 12 {
		t.Fatal("polls an hour:", polls)
	}
	// Dials in the second hour the Mac is away.
	var clock time.Duration
	attempts, full := 0, 0
	for misses := 0; clock < 2*time.Hour; misses++ {
		wait, all := retryPlan(misses, false)
		if clock >= time.Hour {
			attempts++
			if all {
				full++
			}
		}
		clock += wait
	}
	if attempts > 31 || full > 8 {
		t.Fatal("attempts an hour:", attempts, "to every address:", full)
	}
	if wait, all := retryPlan(1000, true); wait != syncLook || all || time.Hour/wait > 360 {
		t.Fatal("with the desk on the screen:", wait, all)
	}
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	// An edit during a long pause is sent at once.
	p.twin.tried.Store(p.desk(p.reader).ID)
	done := make(chan bool)
	go func() { done <- p.twin.pause(context.Background(), time.Now(), time.Minute, false) }()
	time.Sleep(20 * time.Millisecond)
	edit(t, p.reader, set("pet", "rabbit"))
	select {
	case again := <-done:
		if !again {
			t.Fatal("kept the long waits")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("an edit waited for the next attempt")
	}
	// The held request really stays open until its time, then ends quietly.
	p.hub.wait = 300 * time.Millisecond
	p.meet()
	p.twin.status.set("connected")
	started := time.Now()
	if err := p.twin.round(context.Background()); err != nil || time.Since(started) < 250*time.Millisecond {
		t.Fatal("not held", err, time.Since(started))
	}
}

func TestFirstMeetingKeepsOneOfEachEvent(t *testing.T) {
	row := func(id int, title string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"id":"%032x","time":"2024-01-02T10:00","title":%q}`, id, title))
	}
	add := func(i int, value json.RawMessage) fields {
		return fields{"kind": encoded("AddEvent"), "index": encoded(i), "value": value}
	}
	mine := deskWith(t, newDesk(mergeDay), add(0, row(1, "Same")), add(1, row(2, "Mac")))
	theirs := deskWith(t, newDesk(mergeDay), add(0, row(9, "Same")), add(1, row(2, "Kindle")))
	for _, times := range [][2]int64{{1, 2}, {2, 1}} {
		var titles []string
		for _, event := range rowsOf(parts(t, merge3(nil, mine, theirs, times[0], times[1]))["events"]) {
			var e struct{ Title string }
			deskDecode(event, &e)
			titles = append(titles, e.Title)
		}
		slices.Sort(titles)
		if strings.Join(titles, " ") != "Kindle Mac Same" {
			t.Fatal(titles)
		}
	}
}

func TestBrokenPeerInputIsRefused(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	ask := func(method, path string, body []byte) int {
		_, code, err := p.twin.fetch(context.Background(), method, path, body, syncBody)
		if err != nil {
			t.Fatal(err)
		}
		return code
	}
	good := syncRequest{Session: p.twin.session, Began: p.twin.began, Turn: 1000, Now: time.Now().UnixMilli()}
	odd := good
	odd.State, odd.ID = json.RawMessage(`{"pet":"dog"}`), strings.Repeat("a", 64)
	unknown := good
	unknown.Turn++
	unknown.ID, unknown.Base, unknown.N = strings.Repeat("b", 64), strings.Repeat("b", 64), 77
	for _, c := range []struct {
		method, path string
		body         []byte
		want         int
	}{
		{"POST", "/v2/sync", []byte("{"), 422},
		{"POST", "/v2/sync", encoded(syncRequest{Turn: 1}), 422},
		{"POST", "/v2/sync", encoded(odd), 422},
		{"POST", "/v2/sync", encoded(unknown), 409},
		{"GET", "/v2/sync/kept/state.A", nil, 404},
		{"GET", "/v2/sync/asset/" + strings.Repeat("0", 64), nil, 404},
		{"GET", "/v2/other", nil, 404},
		{"DELETE", "/v2/sync", nil, 404},
	} {
		if got := ask(c.method, c.path, c.body); got != c.want {
			t.Errorf("%s %s: %d, want %d", c.method, c.path, got, c.want)
		}
	}
	if p.reader.takeKept("kept-x.json", []byte(`{}`)) == nil || p.reader.takeKept("kept-000000000000-000000000000.json", []byte(`{"items":[]}`)) == nil {
		t.Error("stored a broken report")
	}
}

func newAnswer(serve func(http.ResponseWriter)) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	serve(w)
	return w
}

func TestAnotherReaderDeskDeletesNothing(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.put(p.reader, fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(1)})
	p.meet()
	p.rDir = filepath.Join(privateRoot(t), "another")
	p.reader = openDesk(t, p.rDir, newDesk(mergeDay))
	p.startTwin()
	p.put(p.reader, set("pet", "owl"))
	var m fields
	deskDecode(p.meet().State, &m)
	if len(rowsOf(m["events"])) != 1 {
		t.Fatal("an empty desk on the reader deleted the event")
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestWrongPictureIsNotStored(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	wanted := fingerprint(testPicture(1))
	state := deskWith(t, newDesk(mergeDay), fields{"kind": encoded("AddWallpaper"), "value": encoded(map[string]string{"id": wanted, "name": "A"})})
	asked := 0
	p.twin.client = &http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		asked++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(testPicture(2)))}, nil
	})}
	p.twin.pull(context.Background(), state)
	p.twin.pull(context.Background(), state)
	if len(listAssets(p.rDir)) != 0 || asked != 1 {
		t.Fatal("kept or kept asking for the wrong picture", asked)
	}
}

func TestMidnightIsNotAnEdit(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	p.meet()
	day := encoded("2024-01-01")
	p.put(p.mac, fields{"kind": encoded("SetPriority"), "index": encoded(0), "value": encoded("Mac"), "day": day},
		fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": day})
	p.put(p.reader, fields{"kind": encoded("SetPriority"), "index": encoded(0), "value": encoded("Reader"), "day": day})
	p.put(p.mac, fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")})
	expect(t, p.meet().State, map[string]string{"tasks": `["Reader","","",""]`, "day": `"2024-01-02"`})
}
