package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func followOp(id string, end, left, duration int64, rest bool, credit int64) fields {
	return fields{"kind": encoded("Follow"), "id": encoded(id), "end": encoded(end), "left": encoded(left),
		"duration": encoded(duration), "rest": encoded(rest), "credit": encoded(credit)}
}
func confirmOp(id string) fields { return fields{"kind": encoded("Finish"), "id": encoded(id)} }
func with(op fields, key string, value any) fields {
	next := fields{key: encoded(value)}
	for k, v := range op {
		if k != key {
			next[k] = v
		}
	}
	return next
}

// deskFrom changes fields directly, for moments a test cannot wait for.
func deskFrom(t *testing.T, change map[string]any) []byte {
	t.Helper()
	var m fields
	deskDecode(newDesk(time.Now()), &m)
	for key, value := range change {
		m[key] = encoded(value)
	}
	raw := encoded(m)
	if !validDesk(raw) {
		t.Fatal("fixture", string(raw))
	}
	return raw
}
func stateOf(t *testing.T, a *app) json.RawMessage {
	t.Helper()
	r, err := a.current()
	if err != nil {
		t.Fatal(err)
	}
	return r.State
}
func refused(t *testing.T, a *app, why string, ops ...fields) {
	t.Helper()
	before := a.revision()
	if _, err := a.apply(ops); err != errEdit || a.revision() != before {
		t.Errorf("%s: %v", why, err)
	}
}
func today(minutes int) string { return string(encoded(map[string]int{deskToday(): minutes})) }
func plainFinish(minutes int, rest bool, day string) fields {
	return with(timerOp("Finish", 0, 0, minutes, false, day), "rest", rest)
}
func sampleNow() fields {
	return fields{"kind": encoded("SampleClock"), "value": encoded(time.Now().UnixMilli())}
}

// oldReads is what commit 88ccff3 accepts: three lengths and no newer field.
var oldReads = func(raw []byte) bool {
	var m fields
	n := int64(0)
	deskDecode(raw, &m)
	deskDecode(m["duration"], &n)
	return validDesk(raw) && m["follow"] == nil && m["followed"] == nil && (n == 5 || n == 25 || n == 50)
}

func TestFollowRules(t *testing.T) {
	a := openDesk(t, privateRoot(t)+"/desk", newDesk(time.Now()))
	now := time.Now().UnixMilli()
	good := followOp("kite-1", now+570000, 600, 90, false, 10)
	for why, op := range map[string]fields{
		"no length":           with(good, "duration", 0),
		"too long":            with(good, "duration", 601),
		"part of a minute":    with(good, "duration", 10.5),
		"nothing left":        with(with(with(good, "left", 0), "end", now), "credit", 0),
		"more left than long": with(with(good, "left", 5401), "end", now+5401000),
		"starts later":        with(good, "end", now+610000),
		"started long before": with(good, "end", now+600000-61000),
		"negative end":        with(good, "end", -1),
		"full credit midway":  with(good, "credit", 90),
		"credit over left":    with(good, "credit", 11),
		"negative credit":     with(good, "credit", -1),
		"credit for a break":  with(good, "rest", true),
		"empty name":          with(good, "id", ""),
		"spaces in the name":  with(good, "id", "a b"),
		"unknown key":         with(good, "extra", 1),
		"replace not a bool":  with(good, "replace", nil),
	} {
		refused(t, a, why, op)
	}
	refused(t, a, "two timer edits", good, good)
	refused(t, a, "unknown block", confirmOp("kite-1"))
	edit(t, a, good)
	expect(t, stateOf(t, a), map[string]string{"duration": "90", "left": "600", "rest": "false", "localSelected": "true", "follow": `{"id":"kite-1","credit":10}`})

	// The same news again saves nothing. Time passed, so less is left.
	before := a.revision()
	edit(t, a, with(good, "left", 590))
	if a.revision() != before {
		t.Error("a repeat was saved")
	}
	refused(t, a, "too early", confirmOp("kite-1"))
	other := followOp("kite-2", now+420000, 420, 7, true, 0)
	refused(t, a, "another block", other)
	refused(t, a, "another block", with(other, "replace", false))
	// A pause and a longer block keep the credit of the first sight.
	edit(t, a, with(with(good, "end", 0), "left", 300))
	refused(t, a, "credit grew alone", with(with(with(good, "end", 0), "left", 300), "credit", 11))
	edit(t, a, with(with(with(with(good, "end", 0), "left", 600), "duration", 95), "credit", 15))
	edit(t, a, with(other, "replace", true))
	expect(t, stateOf(t, a), map[string]string{"duration": "7", "rest": "true", "follow": `{"id":"kite-2","credit":0}`, "history": "{}"})
	for _, minutes := range []int64{1, 600} {
		edit(t, a, with(followOp("edge", time.Now().UnixMilli()+minutes*60000, minutes*60, minutes, false, minutes), "replace", true))
	}
	// A held or doubtful clock stops both edits.
	held := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, map[string]any{"clockHold": true}))
	refused(t, held, "held clock", good)
	refused(t, held, "held clock, paused", with(good, "end", 0))
	edit(t, a, timerOp("Reset", 0, 1500, 25, true, ""))
	if parts(t, stateOf(t, a))["follow"] != nil {
		t.Error("a reset kept the mirrored block")
	}
	back := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, map[string]any{"lastTrustedMs": now + 120000}))
	refused(t, back, "clock went back", good)
	jumped := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, map[string]any{"followed": []endedBlock{{"kite-1", now - 1000, 10, false}}}))
	jumped.clockBase, jumped.wallBase = time.Now(), time.Now().UnixMilli()-3600000
	refused(t, jumped, "clock jumped", confirmOp("kite-1"))
	refused(t, jumped, "clock jumped", good)
}

func TestFollowedBlockCountsOnceWhenConfirmed(t *testing.T) {
	root := privateRoot(t) + "/desk"
	a := openDesk(t, root, newDesk(time.Now()))
	end := time.Now().UnixMilli() - 5
	// Joined with 20 minutes left. Its last second is reported here.
	edit(t, a, followOp("kite", 0, 1200, 90, false, 20))
	edit(t, a, followOp("kite", end, 1, 90, false, 20))
	refused(t, a, "the page cannot count it", sampleNow(), plainFinish(90, false, deskToday()))
	edit(t, a, sampleNow(), plainFinish(90, false, ""))
	expect(t, stateOf(t, a), map[string]string{"history": "{}", "count": "0", "end": "0", "left": "0", "localSelected": "false"})
	a = openDesk(t, root, nil) // the desk restarts and starts a block of its own
	edit(t, a, timerOp("Reset", 0, 1500, 25, true, ""))
	now := time.Now().UnixMilli()
	edit(t, a, fields{"kind": encoded("SampleClock"), "value": encoded(now)}, timerOp("Start", now+1500000, 1500, 25, true, ""))
	for range 3 {
		edit(t, a, confirmOp("kite"))
	}
	a = openDesk(t, root, nil)
	edit(t, a, confirmOp("kite"))
	expect(t, stateOf(t, a), map[string]string{"history": today(20), "count": "1", "end": string(encoded(now + 1500000))})
	refused(t, a, "a counted block came back", with(followOp("kite", 0, 60, 90, false, 1), "replace", true))

	// The other order: the app confirms before the page noticed the end.
	b := openDesk(t, privateRoot(t)+"/desk", newDesk(time.Now()))
	edit(t, b, followOp("kite", end, 1, 7, true, 0))
	edit(t, b, confirmOp("kite"))
	expect(t, stateOf(t, b), map[string]string{"history": "{}", "count": "0", "end": "0", "rest": "true"})
	// An ended block that got more time runs again and counts once.
	c := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, map[string]any{"followed": []endedBlock{{"kite", end, 25, false}}}))
	refused(t, c, "credit over both parts", followOp("kite", 0, 300, 30, false, 30+1))
	edit(t, c, followOp("kite", 0, 300, 35, false, 30))
	edit(t, c, followOp("kite", time.Now().UnixMilli()-5, 1, 35, false, 30))
	edit(t, c, confirmOp("kite"))
	expect(t, stateOf(t, c), map[string]string{"history": today(30), "count": "1"})
}

func TestReopenedDeskNeverCountsAMirroredBlock(t *testing.T) {
	// Kitestring was reset while the desk was closed and never comes back.
	end := time.Now().UnixMilli() - 60000
	block := map[string]any{"duration": 25, "left": 1500, "end": end, "rest": false, "localSelected": true, "follow": joined{"kite", 25}}
	a := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, block))
	edit(t, a, sampleNow(), plainFinish(25, false, ""))
	edit(t, a, timerOp("Reset", 0, 1500, 25, true, ""))
	expect(t, stateOf(t, a), map[string]string{"history": "{}", "count": "0"})
	if parts(t, stateOf(t, a))["follow"] != nil {
		t.Error("still mirrored")
	}
	// The next block arrives before the page opens. A block of the desk's own
	// is counted first. A mirrored one still waits.
	next := followOp("next", time.Now().UnixMilli()+300000, 300, 5, false, 5)
	b := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, block))
	edit(t, b, next)
	expect(t, stateOf(t, b), map[string]string{"history": "{}", "duration": "5", "rest": "false"})
	edit(t, b, confirmOp("kite"))
	expect(t, stateOf(t, b), map[string]string{"history": string(encoded(map[string]int{deskDay(end): 25}))})
	delete(block, "follow")
	c := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, block))
	edit(t, c, next)
	expect(t, stateOf(t, c), map[string]string{"history": string(encoded(map[string]int{deskDay(end): 25}))})
}

func TestFollowedBlockAcrossMidnight(t *testing.T) {
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	late := midnight.Add(-time.Minute)
	yesterday := late.Format(time.DateOnly)
	raw := deskFrom(t, map[string]any{"day": yesterday, "count": 2, "history": map[string]int{yesterday: 50},
		"duration": 90, "left": 5400, "end": late.UnixMilli(), "follow": joined{"kite", 40}})
	want := string(encoded(map[string]int{yesterday: 90}))
	roll := fields{"kind": encoded("NextDay"), "value": encoded(deskToday())}
	for name, steps := range map[string][][]fields{
		"day first":     {{roll}, {confirmOp("kite")}},
		"one save":      {{roll, confirmOp("kite")}},
		"confirm first": {{confirmOp("kite")}, {roll}},
		"page first":    {{roll, sampleNow(), plainFinish(90, false, "")}, {confirmOp("kite")}, {confirmOp("kite")}},
	} {
		a := openDesk(t, privateRoot(t)+"/desk", raw)
		for _, ops := range steps {
			edit(t, a, ops...)
		}
		expect(t, stateOf(t, a), map[string]string{"history": want, "count": "0", "day": string(encoded(deskToday()))})
		if t.Failed() {
			t.Fatal(name)
		}
	}
}

func TestLengthDoesNotDecideTheKind(t *testing.T) {
	a := openDesk(t, privateRoot(t)+"/desk", newDesk(time.Now()))
	for _, c := range []struct {
		minutes int
		rest    bool
	}{{5, false}, {5, true}, {90, false}, {7, true}, {25, true}, {1, false}, {600, false}} {
		op := func(kind string, end int64, left int) fields {
			return with(timerOp(kind, end, left, c.minutes, true, ""), "rest", c.rest)
		}
		edit(t, a, op("Reset", 0, c.minutes*60))
		now := time.Now().UnixMilli()
		start := op("Start", now+int64(c.minutes)*60000, c.minutes*60)
		sample := fields{"kind": encoded("SampleClock"), "value": encoded(now)}
		refused(t, a, "kind changed at the start", sample, with(start, "rest", !c.rest))
		edit(t, a, sample, start)
		refused(t, a, "kind changed at the pause", with(op("Pause", 0, c.minutes*60), "rest", !c.rest))
		edit(t, a, op("Pause", 0, c.minutes*60))
	}
	refused(t, a, "too long", timerOp("Reset", 0, 601*60, 601, true, ""))
	paused, err := pausedCopy(deskFrom(t, map[string]any{"duration": 90, "left": 5400, "end": 9000000}), 9000000-60000)
	if err != nil || !validDesk(paused) {
		t.Fatal(err)
	}
	expect(t, paused, map[string]string{"left": "60"})
}

func TestStoredFollowIsChecked(t *testing.T) {
	row := endedBlock{"a", 1, 1, true}
	many := make([]endedBlock, maxEnded+1)
	for i := range many {
		many[i] = endedBlock{string(rune('a' + i)), 1, 1, true}
	}
	for _, bad := range []map[string]any{{"duration": 601}, {"duration": 0}, {"follow": joined{"", 1}}, {"follow": joined{"a", 26}}, {"follow": joined{"a", -1}},
		{"follow": map[string]any{"id": "a"}}, {"follow": joined{"a", 1}, "rest": true}, {"followed": []endedBlock{}}, {"followed": []endedBlock{row, row}},
		{"followed": many}, {"followed": []endedBlock{{"a", 0, 1, true}}}, {"followed": []endedBlock{{"a", 1, 601, true}}}, {"followed": []any{map[string]any{"id": "a"}}}} {
		var m fields
		deskDecode(newDesk(time.Now()), &m)
		for k, v := range bad {
			m[k] = encoded(v)
		}
		if validDesk(encoded(m)) {
			t.Error(string(encoded(bad)))
		}
	}
	s := fields{}
	s.keepEnded(many)
	if got := endedIn(s); len(got) != maxEnded || got[0].ID != "b" {
		t.Error(got)
	}
}

func TestOrdinaryTimersKeepTheOldShape(t *testing.T) {
	a := openDesk(t, privateRoot(t)+"/desk", newDesk(time.Now()))
	keys := len(parts(t, stateOf(t, a)))
	for _, minutes := range []int{25, 50, 5} {
		now := time.Now().UnixMilli()
		edit(t, a, timerOp("Reset", 0, minutes*60, minutes, true, ""))
		edit(t, a, fields{"kind": encoded("SampleClock"), "value": encoded(now)}, timerOp("Start", now+int64(minutes)*60000, minutes*60, minutes, true, ""))
		if raw := stateOf(t, a); !oldReads(raw) || len(parts(t, raw)) != keys+4 {
			t.Fatal(string(raw))
		}
		edit(t, a, timerOp("Pause", 0, minutes*60, minutes, true, ""))
	}
	end := time.Now().UnixMilli() - 5
	b := openDesk(t, privateRoot(t)+"/desk", deskFrom(t, map[string]any{"end": end}))
	edit(t, b, sampleNow(), timerOp("Finish", 0, 0, 25, false, deskDay(end)))
	if !oldReads(stateOf(t, b)) || oldReads(deskFrom(t, map[string]any{"duration": 90})) || oldReads(deskFrom(t, map[string]any{"follow": joined{"a", 1}})) {
		t.Fatal("old shape")
	}
}

func TestMergeCountsAMirroredBlockOnce(t *testing.T) {
	end := time.Now().UnixMilli() - 1000
	base := deskFrom(t, map[string]any{"duration": 90, "left": 5400, "end": end, "rest": false, "follow": joined{"kite", 90}})
	ended := deskWith(t, base, sampleNow(), plainFinish(90, false, ""))
	counted := deskWith(t, base, confirmOp("kite"))
	day := deskDay(end)
	minutes := func(n int) string { return string(encoded(map[string]int{day: n})) }
	own := deskWith(t, ended, timerOp("Reset", 0, 5400, 90, true, ""))
	own = deskWith(t, own, with(timerOp("Start", end, 5400, 90, true, ""), "rest", false), sampleNow(), plainFinish(90, false, day))
	for _, times := range [][2]int64{{1, 2}, {2, 1}} {
		got := merge3(base, counted, ended, times[0], times[1])
		expect(t, got, map[string]string{"history": minutes(90), "count": "1"})
		again := deskWith(t, got, confirmOp("kite"))
		expect(t, again, map[string]string{"history": minutes(90)})
		expect(t, merge3(base, ended, ended, times[0], times[1]), map[string]string{"history": "{}"})
		// The Kindle also finished a 90 minute block of its own.
		expect(t, merge3(base, counted, own, times[0], times[1]), map[string]string{"history": minutes(180), "count": "2"})
		// One side still shows the block as running after it was counted.
		stale := merge3(base, counted, deskWith(t, base, with(timerOp("Pause", 0, 60, 90, true, ""), "rest", false)), times[0], times[1])
		expect(t, stale, map[string]string{"history": minutes(90), "end": "0", "left": "0"})
		if parts(t, stale)["follow"] != nil {
			t.Error("a counted block is still on the timer")
		}
		// Two devices that each finished one 90 minute block the desk owned.
		plain := deskFrom(t, map[string]any{"duration": 90, "left": 5400, "end": end, "rest": false})
		done := deskWith(t, plain, sampleNow(), plainFinish(90, false, day))
		expect(t, merge3(plain, done, done, times[0], times[1]), map[string]string{"history": minutes(90), "count": "1"})
	}
}

// before88 stands between the two devices like an older copy of the other one:
// it says nothing about timers and refuses a desk it cannot read.
type before88 struct {
	t    *testing.T
	next http.Handler
}

func (o before88) check(raw []byte) {
	var m struct{ State json.RawMessage }
	if json.Unmarshal(raw, &m) == nil && m.State != nil && !oldReads(m.State) {
		o.t.Errorf("sent an old peer %s", m.State)
	}
}
func (o before88) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	r.Header.Del("X-Pixel-Awake")
	r.Header.Del(timerHeader)
	body, _ := io.ReadAll(r.Body)
	o.check(body)
	r.Body = io.NopCloser(bytes.NewReader(body))
	seen := httptest.NewRecorder()
	o.next.ServeHTTP(seen, r)
	o.check(seen.Body.Bytes())
	seen.Header().Del("X-Pixel-Awake")
	seen.Header().Del(timerHeader)
	for k, v := range seen.Header() {
		w.Header()[k] = v
	}
	w.WriteHeader(seen.Code)
	w.Write(seen.Body.Bytes())
}
func (p *syncPair) oldLink() {
	p.stopHub()
	server := p.hub.server()
	server.Handler = before88{p.t, p.hub}
	p.address, p.stopHub = serveFixture(p.t, server, p.address)
	p.twin.link.CloseIdleConnections()
	p.twin.asked = false
}
func (p *syncPair) rounds(n int) {
	p.t.Helper()
	for range n {
		if err := p.twin.round(context.Background()); err != nil {
			p.t.Fatal(err)
		}
	}
}

func TestOldPeerKeepsEverythingButTheTimer(t *testing.T) {
	for _, macHolds := range []bool{true, false} {
		p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
		holder, other := p.mac, p.reader
		if !macHolds {
			holder, other = p.reader, p.mac
		}
		p.meet()
		p.oldLink()
		edit(t, holder, followOp("kite", time.Now().UnixMilli()+5400000, 5400, 90, false, 90), set("pet", "owl"))
		p.rounds(2)
		time.Sleep(5 * time.Millisecond)
		edit(t, other, set("theme", "press"))
		p.rounds(2)
		expect(t, stateOf(t, other), map[string]string{"pet": `"owl"`, "theme": `"press"`, "duration": "25", "left": "1500"})
		expect(t, stateOf(t, holder), map[string]string{"theme": `"press"`, "duration": "90", "follow": `{"id":"kite","credit":90}`})
		if !holder.timerHeld.Load() || other.timerHeld.Load() {
			t.Error("held back without saying so")
		}
		holder.peerStatus = func() (string, int64) { return "connected", 1 }
		if holder.peerNews() != "timer" {
			t.Error("the page was not told")
		}
		// Nothing changed, so a round sends no desk.
		before := []uint64{p.mac.revision(), p.reader.revision()}
		p.rounds(3)
		if p.mac.revision() != before[0] || p.reader.revision() != before[1] {
			t.Error("rounds keep saving")
		}
		// Each device finishes its own block. Both count.
		end := time.Now().UnixMilli() - 5
		finish := func(state json.RawMessage) (json.RawMessage, error) {
			next, ok := applyEdits(state, []fields{timerOp("Start", end, 1500, 25, true, ""), sampleNow(), timerOp("Finish", 0, 0, 25, false, deskDay(end))})
			if !ok {
				return nil, errEdit
			}
			return next, nil
		}
		if _, err := other.update(finish); err != nil {
			t.Fatal(err)
		}
		time.Sleep(5 * time.Millisecond)
		edit(t, holder, with(followOp("kite", end, 1, 90, false, 90), "replace", true))
		edit(t, holder, confirmOp("kite"))
		p.rounds(3)
		for _, a := range []*app{holder, other} {
			expect(t, stateOf(t, a), map[string]string{"history": string(encoded(map[string]int{deskDay(end): 115})), "count": "2"})
		}
		// A length both know is shared again. The list of ended blocks is not.
		edit(t, holder, timerOp("Reset", 0, 3000, 50, true, ""))
		p.rounds(2)
		expect(t, stateOf(t, other), map[string]string{"duration": "50", "left": "3000"})
		if !strings.Contains(string(stateOf(t, holder)), `"counted":true`) || !oldReads(stateOf(t, other)) {
			t.Error("ended blocks")
		}
		// The other device is updated.
		edit(t, holder, followOp("long", 0, 600, 600, false, 10))
		p.rounds(2)
		p.restartHub()
		p.restartTwin()
		if macHolds {
			holder = p.mac
		} else {
			holder = p.reader
		}
		expect(t, p.meet().State, map[string]string{"duration": "600", "follow": `{"id":"long","credit":10}`})
		if holder.timerHeld.Load() {
			t.Error("still held back")
		}
		p.stopHub()
	}
}

func TestOldPeerTimerChosenLaterWins(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.oldLink()
	edit(t, p.mac, followOp("kite", 0, 5400, 90, false, 90))
	p.rounds(2)
	time.Sleep(5 * time.Millisecond)
	edit(t, p.reader, timerOp("Reset", 0, 3000, 50, true, ""))
	p.rounds(2)
	expect(t, stateOf(t, p.mac), map[string]string{"duration": "50"})
	if p.mac.timerHeld.Load() || parts(t, stateOf(t, p.mac))["follow"] != nil {
		t.Error("held")
	}
	p.stopHub()
}

// The old peer was running a timer of its own when this desk began a mirrored
// block. That timer runs out later. It must not end the block, and once both
// are over and nothing is held back, both have counted.
func TestOldPeerTimerRunsOutWhileHeld(t *testing.T) {
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.oldLink()
	raw := func(a *app, ops ...fields) {
		t.Helper()
		time.Sleep(3 * time.Millisecond)
		if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
			next, ok := applyEdits(state, ops)
			if !ok {
				return nil, errEdit
			}
			return next, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	end := time.Now().UnixMilli() - 5000
	raw(p.reader, timerOp("Start", end, 1500, 25, true, ""))
	raw(p.mac, followOp("kite", 0, 5400, 90, false, 90))
	p.rounds(2)
	raw(p.mac, followOp("kite", end+4000, 5400, 90, false, 90), confirmOp("kite"), timerOp("Reset", 0, 5400, 90, true, ""), followOp("next", 0, 5400, 90, false, 90))
	raw(p.reader, sampleNow(), timerOp("Finish", 0, 0, 25, false, deskDay(end)))
	p.rounds(2)
	want := map[string]string{"follow": `{"id":"next","credit":90}`, "duration": "90", "history": string(encoded(map[string]int{deskDay(end): 115}))}
	expect(t, stateOf(t, p.mac), want)
	delete(want, "follow")
	want["duration"] = "25"
	expect(t, stateOf(t, p.reader), want)
	p.stopHub()

	// The same, but this desk returns to a plain timer before the other ends.
	p = newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	p.oldLink()
	raw(p.reader, timerOp("Start", end, 1500, 25, true, ""))
	raw(p.mac, followOp("kite", 0, 5400, 90, false, 90))
	p.rounds(2)
	raw(p.mac, followOp("kite", end+4000, 5400, 90, false, 90), confirmOp("kite"), timerOp("Reset", 0, 3000, 50, true, ""))
	raw(p.reader, sampleNow(), timerOp("Finish", 0, 0, 25, false, deskDay(end)))
	p.rounds(2)
	for _, a := range []*app{p.mac, p.reader} {
		expect(t, stateOf(t, a), map[string]string{"duration": "50", "history": string(encoded(map[string]int{deskDay(end): 115}))})
	}
	p.stopHub()
}

func TestTimersStartedApart(t *testing.T) {
	end := time.Now().UnixMilli() - 5000
	start := func(end int64) []fields { return []fields{timerOp("Start", end, 1500, 25, true, "")} }
	finish := func(end int64) []fields {
		return []fields{sampleNow(), timerOp("Finish", 0, 0, 25, false, deskDay(end))}
	}
	raw := func(s *syncState, ops []fields) {
		t.Helper()
		time.Sleep(3 * time.Millisecond)
		if _, err := s.a.update(func(state json.RawMessage) (json.RawMessage, error) {
			next, ok := applyEdits(state, ops)
			if !ok {
				return nil, errEdit
			}
			return next, nil
		}); err != nil {
			t.Fatal(err)
		}
		s.observe()
	}
	// The Mac's timer runs out after the Kindle started another one.
	p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	raw(p.hub.s, start(end))
	raw(p.twin.s, start(end+1))
	raw(p.hub.s, finish(end))
	expect(t, p.meet().State, map[string]string{"end": string(encoded(end + 1)), "history": string(encoded(map[string]int{deskDay(end): 25}))})
	p.stopHub()

	// Both ran out, and the answer that told the Kindle of the Mac's was lost.
	p = newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
	p.meet()
	raw(p.twin.s, start(end+1))
	raw(p.hub.s, start(end))
	p.twin.loseReply = func() bool { return true }
	_ = p.twin.round(context.Background())
	raw(p.twin.s, finish(end+1))
	raw(p.hub.s, finish(end))
	expect(t, p.meet().State, map[string]string{"history": string(encoded(map[string]int{deskDay(end): 50})), "count": "2"})
	p.stopHub()
}

func TestOldPeerIsSentOnlyTimersItKnows(t *testing.T) {
	for _, c := range []struct {
		minutes, credit int64
		rest, known     bool
	}{{25, 25, false, false}, {50, 50, false, false}, {5, 0, true, false}, {5, 0, false, true}, {25, 0, true, true}, {7, 0, true, true}} {
		for _, macHolds := range []bool{true, false} {
			p := newSyncPair(t, newDesk(time.Now()), newDesk(time.Now()))
			edit(t, p.mac, timerOp("Reset", 0, 3000, 50, true, ""))
			p.meet()
			p.oldLink()
			holder, other := p.mac, p.reader
			if !macHolds {
				holder, other = other, holder
			}
			// "known" uses the desk's own timer: the length is familiar, the kind is not.
			op := followOp("kite", 0, c.minutes*60, c.minutes, c.rest, c.credit)
			if c.known {
				op = with(timerOp("Reset", 0, int(c.minutes*60), int(c.minutes), true, ""), "rest", c.rest)
			}
			edit(t, holder, op, set("pet", "owl"))
			p.rounds(3)
			expect(t, stateOf(t, other), map[string]string{"pet": `"owl"`, "duration": "50", "left": "3000"})
			expect(t, stateOf(t, holder), map[string]string{"duration": string(encoded(c.minutes))})
			p.stopHub()
		}
	}
}

func TestExtendedBlockOutlivesItsFirstEnd(t *testing.T) {
	end := time.Now().UnixMilli() - 1000
	base := deskFrom(t, map[string]any{"duration": 25, "left": 1500, "end": end, "rest": false, "follow": joined{"kite", 25}})
	ended := deskWith(t, base, sampleNow(), plainFinish(25, false, ""))
	longer := deskWith(t, base, followOp("kite", 0, 300, 30, false, 30))
	for _, times := range [][2]int64{{1, 2}, {2, 1}} {
		got := merge3(base, longer, ended, times[0], times[1])
		expect(t, got, map[string]string{"left": "300", "follow": `{"id":"kite","credit":30}`})
		if parts(t, got)["followed"] != nil {
			t.Error("the block is both on the timer and over")
		}
	}
}

// A peer from before edit times ran on, so its timer looks newer when it ends.
func TestWithheldTimerIsPutBack(t *testing.T) {
	own := deskFrom(t, map[string]any{"duration": 90, "left": 5400, "rest": false})
	shown := deskFrom(t, map[string]any{"end": 5})
	h := withhold(false, own, timerPart(shown))
	mine, theirs := edits{Ms: map[string]int64{"timer": 1}}, edits{Ms: map[string]int64{"timer": 9}}
	put := func(theirDesk []byte) (merged, string) {
		got := h.restore(own, merged{State: theirDesk, Edits: theirs.copied()}, mine, theirs)
		return got, string(parts(t, got.State)["duration"])
	}
	if got, length := put(deskFrom(t, map[string]any{"left": 0, "end": 0})); length != "90" || got.Edits.at("timer") != 1 {
		t.Error("a timer that ran out replaced ours", length, got.Edits)
	}
	if got, length := put(deskFrom(t, map[string]any{"left": 1200, "end": 0})); length != "25" || got.Edits.at("timer") != 9 {
		t.Error("a later pause did not win", length, got.Edits)
	}
}
