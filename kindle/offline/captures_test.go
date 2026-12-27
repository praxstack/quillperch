package main

import (
	"context"
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"
	"time"
)

func captureAdd(i int, text string) fields {
	return fields{"kind": encoded("AddCapture"), "value": encoded(map[string]any{"id": fmt.Sprintf("%032x", i), "text": text, "at": 1700000000000 + i, "done": false})}
}

func TestCaptureEdits(t *testing.T) {
	base := newDesk(mergeDay)
	add := captureAdd(1, strings.Repeat("🌱", 140))
	saved := deskWith(t, base, add, add)
	for _, bad := range []fields{captureAdd(2, " "), captureAdd(2, strings.Repeat("🌱", 141)), captureAdd(1, "different")} {
		if _, ok := applyEdits(saved, []fields{bad}); ok {
			t.Error("invalid capture accepted")
		}
	}
	for k, v := range map[string]any{"id": "short", "at": -1, "done": "false", "unknown": true} {
		op := captureAdd(2, "test")
		var row fields
		deskDecode(op["value"], &row)
		row[k] = encoded(v)
		op["value"] = encoded(row)
		if _, ok := applyEdits(saved, []fields{op}); ok {
			t.Error("accepted", k)
		}
	}
	if len(rowsOf(parts(t, saved)["captures"])) != 1 {
		t.Fatal("duplicated capture")
	}
}

func TestCaptureMergeByID(t *testing.T) {
	base := deskWith(t, newDesk(mergeDay), captureAdd(1, "read"))
	done := fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", 1))}
	a := deskWith(t, base, done, captureAdd(2, "two"))
	b := deskWith(t, base, captureAdd(3, "three"))
	for _, merged := range [][]byte{merge3(base, a, b, 1, 2), merge3(base, b, a, 2, 1)} {
		var rows []struct {
			Text string
			Done bool
		}
		deskDecode(parts(t, merged)["captures"], &rows)
		if len(rows) != 3 || !rows[0].Done || rows[1].Text != "three" || rows[2].Text != "two" {
			t.Fatal(rows)
		}
	}
	conflict := mergeDesks(nil, a, deskWith(t, newDesk(mergeDay), captureAdd(2, "collision")), at(1), at(2))
	var joined []struct{ ID, Text string }
	deskDecode(parts(t, conflict.State)["captures"], &joined)
	if len(conflict.Left) != 0 || len(joined) != 3 || !strings.Contains(string(conflict.State), `"two"`) || !strings.Contains(string(conflict.State), `"collision"`) {
		t.Fatal(joined, conflict.Left)
	}
}
func TestCaptureCapacity(t *testing.T) {
	var ops []fields
	for i := 1; i <= 100; i++ {
		ops = append(ops, captureAdd(i, fmt.Sprint(i)))
	}
	base := deskWith(t, newDesk(mergeDay), ops[:99]...)
	a := deskWith(t, base, ops[99])
	if _, ok := applyEdits(a, []fields{captureAdd(101, "extra")}); ok {
		t.Error("silently evicted a thought")
	}
	b := deskWith(t, base, captureAdd(101, "extra"))
	m := mergeDesks(base, a, b, at(2), at(1))
	if !same(parts(t, m.State)["captures"], parts(t, a)["captures"]) || len(m.Left) != 0 {
		t.Fatal("overflow changed the local list or sent words to See it", m.Left)
	}
	p := newSyncPair(t, base, base)
	defer p.stopHub()
	p.meet()
	edit(t, p.mac, ops[99], set("pet", "owl"))
	edit(t, p.reader, captureAdd(101, "extra"), set("theme", "press"))
	p.lose()
	p.rounds(2)
	for device, before := range map[*app][]byte{p.mac: a, p.reader: b} {
		device.peerStatus = func() (string, int64) { return "connected", 1 }
		state := stateOf(t, device)
		expect(t, state, map[string]string{"theme": `"press"`, "pet": `"owl"`})
		if !same(parts(t, state)["captures"], parts(t, before)["captures"]) || device.peerNews() != "captures" || len(device.keptFiles("kept-")) != 0 {
			t.Fatal("full lists must stay separate", device.peerNews())
		}
	}
	link := p.hub.s.file.Link
	if parts(t, link.Sent.State)["captures"] != nil {
		t.Fatal("sent a partial list")
	}
	// Once the other fields agree, wait for an edit instead of polling.
	p.twin.status.set("connected")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.twin.round(ctx) }()
	p.waiting()
	edit(t, p.mac, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", 1))})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	p.twin.status.set("away")
	got := p.meet()
	rows := rowsOf(parts(t, got.State)["captures"])
	if len(rows) != 100 || p.mac.peerNews() != "connected" || p.reader.peerNews() != "connected" {
		t.Fatal(len(rows), p.mac.peerNews(), p.reader.peerNews())
	}
	for _, row := range rows {
		if rowID(row) == fmt.Sprintf("%032x", 1) {
			t.Fatal("removed an open thought")
		}
	}
}

func TestCaptureDoneOnFirstMeeting(t *testing.T) {
	open := deskWith(t, newDesk(mergeDay), captureAdd(1, "read"))
	done := deskWith(t, open, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", 1))})
	for _, state := range [][]byte{merge3(nil, open, done, 2, 1), merge3(nil, done, open, 1, 2)} {
		if !same(parts(t, state)["captures"], parts(t, done)["captures"]) {
			t.Fatal("completed thought came back")
		}
	}
}

func TestOldestDoneByTimeIncludingMerge(t *testing.T) {
	var ops []fields
	for i := 99; i > 0; i-- {
		ops = append(ops, captureAdd(i, fmt.Sprint(i)))
	}
	for _, i := range []int{95, 3} {
		ops = append(ops, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", i))})
	}
	base := deskWith(t, newDesk(mergeDay), ops...)
	a := deskWith(t, base, captureAdd(100, "hundred"))
	b := deskWith(t, base, captureAdd(101, "more"))
	for _, result := range []merged{{State: deskWith(t, a, captureAdd(101, "more"))}, mergeDesks(base, a, b, at(1), at(2))} {
		rows := rowsOf(parts(t, result.State)["captures"])
		found := map[string]bool{}
		for _, row := range rows {
			found[rowID(row)] = true
		}
		if len(rows) != 100 || found[fmt.Sprintf("%032x", 3)] || !found[fmt.Sprintf("%032x", 95)] || len(result.Left) != 0 {
			t.Error("wrong eviction", len(rows), result.Left)
		}
	}
}

func TestWelcomeDraftStaysLocal(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer p.stopHub()
	p.meet()
	draft := fields{"kind": encoded("SaveDraft"), "name": encoded("welcome"), "value": encoded(map[string]string{"text": "  Read  "})}
	edit(t, p.reader, draft)
	p.restartTwin()
	if parts(t, p.meet().State)["drafts"] != nil || parts(t, stateOf(t, p.mac))["drafts"] != nil {
		t.Fatal("welcome draft leaked")
	}
	expect(t, stateOf(t, p.reader), map[string]string{"drafts": `{"welcome":{"text":"  Read  "}}`})
	draft["value"] = encoded(map[string]string{"text": strings.Repeat("🌱", 28) + "a"})
	if _, ok := applyEdits(stateOf(t, p.reader), []fields{draft}); ok {
		t.Fatal("accepted more than 56 UTF-16 units")
	}
}

func TestParkDraftSurvivesReopenAndStaysLocal(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer p.stopHub()
	p.meet()
	draft := fields{"kind": encoded("SaveDraft"), "name": encoded("park"), "value": encoded(map[string]string{"text": "  part\nway  "})}
	edit(t, p.reader, draft)
	p.restartTwin()
	if parts(t, p.meet().State)["drafts"] != nil || parts(t, stateOf(t, p.mac))["drafts"] != nil {
		t.Fatal("draft leaked")
	}
	expect(t, stateOf(t, p.reader), map[string]string{"drafts": `{"park":{"text":"  part\nway  "}}`})
	discard := fields{"kind": encoded("DiscardDraft"), "name": encoded("park")}
	if _, ok := applyEdits(stateOf(t, p.reader), []fields{discard, captureAdd(1, "")}); ok {
		t.Fatal("invalid capture committed")
	}
	if _, ok := applyEdits(stateOf(t, p.reader), []fields{captureAdd(1, "part\nway"), discard}); ok {
		t.Fatal("accepted a multiline thought")
	}
	edit(t, p.reader, captureAdd(1, "part way"), discard)
	expect(t, stateOf(t, p.reader), map[string]string{"drafts": "{}"})
}

func TestCaptureMustStartOpenOnOneLine(t *testing.T) {
	for _, text := range []string{"a\rb", "a\nb", "a\x00b", "already done"} {
		op := captureAdd(1, text)
		if text == "already done" {
			var row fields
			deskDecode(op["value"], &row)
			row["done"] = encoded(true)
			op["value"] = encoded(row)
		}
		if _, ok := applyEdits(newDesk(mergeDay), []fields{op}); ok {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestCaptureTieUsesSmallestID(t *testing.T) {
	var ops []fields
	for i := 100; i > 0; i-- {
		op := captureAdd(i, fmt.Sprint(i))
		var row fields
		deskDecode(op["value"], &row)
		row["at"] = encoded(42)
		op["value"] = encoded(row)
		ops = append(ops, op)
		if i <= 2 {
			ops = append(ops, fields{"kind": encoded("DoneCapture"), "name": row["id"]})
		}
	}
	got := deskWith(t, newDesk(mergeDay), append(ops, captureAdd(101, "last"))...)
	rows := rowsOf(parts(t, got)["captures"])
	if len(rows) != 100 || rowID(rows[98]) != fmt.Sprintf("%032x", 2) {
		t.Fatal("eviction depended on list order")
	}
}

func TestCaptureCollisionSurvivesLostAnswer(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer p.stopHub()
	p.meet()
	edit(t, p.mac, captureAdd(1, "Mac"))
	edit(t, p.reader, captureAdd(1, "Reader"))
	p.lose()
	got := p.meet()
	rows := rowsOf(parts(t, got.State)["captures"])
	if len(rows) != 2 || rowID(rows[0]) == rowID(rows[1]) || !strings.Contains(string(got.State), "Mac") || !strings.Contains(string(got.State), "Reader") {
		t.Fatal(string(got.State))
	}
}

func TestCaptureCollisionWithSharedID(t *testing.T) {
	a := deskWith(t, newDesk(mergeDay), captureAdd(1, "original"))
	b := deskWith(t, newDesk(mergeDay), captureAdd(1, "different"))
	for _, got := range [][]byte{merge3(a, a, b, 1, 2), merge3(a, b, a, 2, 1)} {
		if len(rowsOf(parts(t, got)["captures"])) != 2 {
			t.Fatal("lost words under a reused ID")
		}
	}
}

// If only the Mac's one extra row is ticked, the merged desk can equal
// the reader's request. The reader still needs the all clear right away.
func TestFullCaptureWaitEndsEvenWhenReaderHasAllRows(t *testing.T) {
	var ops []fields
	for i := range maxCaptures {
		ops = append(ops, captureAdd(i, fmt.Sprint(i)))
	}
	mac := deskWith(t, newDesk(mergeDay), captureAdd(100, "only on Mac"))
	reader := deskWith(t, newDesk(mergeDay), ops...)
	p := newSyncPair(t, mac, reader)
	defer p.stopHub()
	p.rounds(1)
	if !p.reader.capturesFull.Load() {
		t.Fatal("reader did not see full lists")
	}
	p.twin.status.set("connected")
	ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- p.twin.round(ctx) }()
	p.waiting()
	edit(t, p.mac, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", 100))})
	if err := <-done; err != nil || p.reader.capturesFull.Load() || p.desk(p.mac).ID != p.desk(p.reader).ID {
		t.Fatal("reader kept waiting after the lists fit", err)
	}
}

func TestCaptureSharedIDStaysWithOriginal(t *testing.T) {
	base := deskWith(t, newDesk(mergeDay), captureAdd(1, "zebra"))
	other := deskWith(t, newDesk(mergeDay), captureAdd(1, "apple"))
	for _, state := range [][]byte{merge3(base, base, other, 1, 2), merge3(base, base, other, 2, 1)} {
		var rows []capture
		deskDecode(parts(t, state)["captures"], &rows)
		if len(rows) != 2 || !slices.ContainsFunc(rows, func(row capture) bool {
			return row.ID == fmt.Sprintf("%032x", 1) && row.Text == "zebra"
		}) {
			t.Fatal(rows)
		}
	}
}

func TestCaptureTrimWhileFull(t *testing.T) {
	var ops []fields
	for i := 1; i < maxCaptures; i++ {
		ops = append(ops, captureAdd(i, fmt.Sprint(i)))
	}
	base := deskWith(t, newDesk(mergeDay), ops...)
	p := newSyncPair(t, base, base)
	defer func() { p.stopHub() }()
	p.meet()
	edit(t, p.mac, captureAdd(100, "mac"))
	edit(t, p.reader, captureAdd(101, "reader"))
	p.lose()
	p.rounds(2)
	p.restartHub()
	done := func(i int) fields {
		return fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", i))}
	}
	edit(t, p.mac, done(1), captureAdd(102, "after trimming"))
	edit(t, p.reader, done(2))
	p.rounds(2)
	if p.reader.capturesFull.Load() {
		t.Fatal("trimmed thought came back open and kept the lists full")
	}
	var rows []capture
	deskDecode(parts(t, p.meet().State)["captures"], &rows)
	if len(rows) != 100 || slices.ContainsFunc(rows, func(r capture) bool { return r.Text == "1" || r.Text == "2" }) {
		t.Fatal("wrong rows after sharing resumed")
	}
}

func TestCaptureRandomHistories(t *testing.T) {
	// Reserve all but four slots with untouched open rows.
	const limit = 4
	var fixed []capture
	for i := limit; i < maxCaptures; i++ {
		fixed = append(fixed, capture{ID: fmt.Sprintf("%032x", i), Text: "fixed"})
	}
	desk := func(rows []capture) fields { return fields{"captures": encoded(append(fixed, rows...))} }
	rng := rand.New(rand.NewSource(42))
	open := map[string]bool{}
	var base []capture
	var sides [2][]capture
	n := maxCaptures
	for step := 1; step <= 400; step++ {
		for range 1 + rng.Intn(8) {
			side := &sides[rng.Intn(2)]
			if len(*side) > 0 && rng.Intn(2) == 0 {
				row := &(*side)[rng.Intn(len(*side))]
				row.Done = true
				delete(open, row.Text)
			} else {
				if len(*side) == limit {
					i := oldestDone(*side)
					if i < 0 {
						continue
					}
					*side = slices.Delete(*side, i, i+1)
				}
				n++
				*side = append(*side, capture{ID: fmt.Sprintf("%032x", n), Text: fmt.Sprint(n), At: int64(n)})
				open[fmt.Sprint(n)] = true
			}
		}
		m := merger{base: desk(base), a: desk(sides[0]), b: desk(sides[1]), tie: rng.Intn(2) == 0}
		out := fields{}
		m.captures(out)
		if m.capturesFull != (len(open) > limit) {
			t.Fatalf("step %d: wrong capacity for %v", step, open)
		}
		if m.capturesFull {
			continue
		}
		var joined []capture
		deskDecode(out["captures"], &joined)
		base = nil
		got := map[string]bool{}
		for _, row := range joined {
			if row.Text == "fixed" {
				continue
			}
			base = append(base, row)
			if !row.Done {
				got[row.Text] = true
			}
		}
		if !maps.Equal(got, open) {
			t.Fatalf("step %d: open %v, want %v", step, got, open)
		}
		sides = [2][]capture{slices.Clone(base), slices.Clone(base)}
	}
}

func TestParkOverflowDraft(t *testing.T) {
	base := newDesk(mergeDay)
	save := func(next string) fields {
		return fields{"kind": encoded("SaveDraft"), "name": encoded("park"),
			"value": encoded(map[string]string{"text": strings.Repeat("a", 280), "next": next})}
	}
	op := save(strings.Repeat("🌱", 140))
	saved := deskWith(t, base, op)
	expect(t, saved, map[string]string{"drafts": string(encoded(fields{"park": op["value"]}))})
	if parts(t, shared(saved).State)["drafts"] != nil {
		t.Fatal("draft shared")
	}
	if _, ok := applyEdits(saved, []fields{save(strings.Repeat("a", 281))}); ok {
		t.Fatal("oversized thought")
	}
}

func TestCaptureCollisionRetryAfterAnotherEdit(t *testing.T) {
	p := newSyncPair(t, newDesk(mergeDay), newDesk(mergeDay))
	defer p.stopHub()
	p.meet()
	edit(t, p.mac, captureAdd(1, "apple"))
	edit(t, p.reader, captureAdd(1, "zebra"))
	p.lose()
	edit(t, p.reader, captureAdd(2, "later"))
	var rows []capture
	deskDecode(parts(t, p.meet().State)["captures"], &rows)
	if len(rows) != 3 || slices.ContainsFunc(rows, func(row capture) bool { return row.Done }) {
		t.Fatal(rows)
	}
}

func TestCaptureDoneSurvivesStaleOpenCopy(t *testing.T) {
	open := deskWith(t, newDesk(mergeDay), captureAdd(1, "read"))
	done := deskWith(t, open, fields{"kind": encoded("DoneCapture"), "name": encoded(fmt.Sprintf("%032x", 1))})
	for _, state := range [][]byte{merge3(done, done, open, 1, 2), merge3(done, open, done, 2, 1)} {
		if !same(parts(t, state)["captures"], parts(t, done)["captures"]) {
			t.Fatal("a stale copy reopened a completed thought")
		}
	}
}
