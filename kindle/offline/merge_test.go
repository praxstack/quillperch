package main

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func deskWith(t *testing.T, from []byte, ops ...fields) json.RawMessage {
	t.Helper()
	next, ok := applyEdits(from, ops)
	if !ok {
		t.Fatal("fixture edit", string(encoded(ops)))
	}
	return next
}
func set(name string, value any) fields {
	return fields{"kind": encoded("SetPreference"), "name": encoded(name), "value": encoded(value)}
}
func timerOp(kind string, end int64, left, duration int, selected bool, day string) fields {
	return fields{"kind": encoded(kind), "end": encoded(end), "left": encoded(left), "duration": encoded(duration),
		"localSelected": encoded(selected), "rest": encoded(duration == 5), "day": encoded(day)}
}
func eventRow(n int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"id":"%032x","time":"2024-01-02T10:00","title":"Event %d"}`, n, n))
}
func quoteRow(n int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"id":"%032x","text":"Quote %d","by":""}`, n, n))
}
func parts(t *testing.T, desk json.RawMessage) fields {
	t.Helper()
	var m fields
	if !validDesk(desk) || !deskDecode(desk, &m) {
		t.Fatal("invalid desk", string(desk))
	}
	return m
}
func expect(t *testing.T, desk json.RawMessage, want map[string]string) {
	t.Helper()
	m := parts(t, desk)
	for key, value := range want {
		if !same(m[key], json.RawMessage(value)) {
			t.Errorf("%s: got %s, want %s", key, m[key], value)
		}
	}
}

// at gives every part of a desk one time.
func at(ms int64) edits { return edits{Ms: map[string]int64{"": ms}} }

func merge3(base, mine, theirs json.RawMessage, mineMs, theirsMs int64) json.RawMessage {
	return mergeDesks(base, mine, theirs, at(mineMs), at(theirsMs)).State
}

var mergeDay = time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)

func TestMergeKeepsSeparateEditsAndNewestConflict(t *testing.T) {
	base := newDesk(mergeDay)
	day := encoded("2024-01-01")
	priority := func(i int, text string) fields {
		return fields{"kind": encoded("SetPriority"), "index": encoded(i), "value": encoded(text), "day": day}
	}
	done := func(i int) fields {
		return fields{"kind": encoded("SetDone"), "index": encoded(i), "value": encoded(true), "day": day}
	}
	note := func(text string) fields {
		return fields{"kind": encoded("SaveNote"), "name": day, "value": encoded(text)}
	}
	base = deskWith(t, base, priority(0, "Read"), priority(1, "Write"))
	mine := deskWith(t, base, set("pet", "owl"), set("theme", "press"), priority(0, "Read more"), priority(2, "Mac"), note("From the Mac"),
		fields{"kind": encoded("SaveDraft"), "name": encoded("card"), "value": json.RawMessage(`{"q":"half","a":""}`)})
	theirs := deskWith(t, base, set("face", "analogue"), set("theme", "quiet"), done(0), done(1), priority(3, "Kindle"), note("From the Kindle"))
	got := merge3(base, mine, theirs, 10, 20)
	expect(t, got, map[string]string{
		"pet": `"owl"`, "face": `"analogue"`, "theme": `"quiet"`,
		"tasks":   `["Read more","Write","Mac","Kindle"]`,
		"done":    `[false,true,false,false]`,
		"journal": `{"2024-01-01":"From the Mac\n\nFrom the Kindle"}`,
		"drafts":  `{"card":{"q":"half","a":""}}`,
	})
	other := merge3(base, theirs, mine, 20, 10)
	if shared(got).ID != shared(other).ID || parts(t, other)["drafts"] != nil {
		t.Fatal("the two sides disagree")
	}
	expect(t, merge3(base, mine, theirs, 20, 10), map[string]string{"theme": `"press"`})
}

func TestMergeListsAndDeletes(t *testing.T) {
	row := func(kind string, value json.RawMessage) fields { return fields{"kind": encoded(kind), "value": value} }
	add := func(i int, value json.RawMessage) fields {
		return fields{"kind": encoded("AddEvent"), "index": encoded(i), "value": value}
	}
	base := deskWith(t, newDesk(mergeDay), add(0, eventRow(1)), add(1, eventRow(2)), row("AddQuote", quoteRow(1)), row("AddQuote", quoteRow(2)))
	mine := deskWith(t, base, add(2, eventRow(3)), fields{"kind": encoded("RemoveEvent"), "index": encoded(0), "value": eventRow(1)}, row("AddQuote", quoteRow(3)))
	theirs := deskWith(t, base, add(2, eventRow(4)), fields{"kind": encoded("RemoveQuote"), "name": encoded(fmt.Sprintf("%032x", 2))})
	got := merge3(base, mine, theirs, 2, 1)
	expect(t, got, map[string]string{
		"events":   string(encoded([]json.RawMessage{eventRow(2), eventRow(3), eventRow(4)})),
		"myQuotes": string(encoded([]json.RawMessage{quoteRow(1), quoteRow(3)})),
	})
	// An imported list gets its names from the first edit on either side.
	old := strings.Replace(string(newDesk(mergeDay)), `"events":[]`, `"events":[{"time":"2024-01-02T09:00","title":"A"},{"time":"2024-01-02T10:00","title":"B"}]`, 1)
	named := deskWith(t, []byte(old), fields{"kind": encoded("IdentifyEvents")}, fields{"kind": encoded("RemoveEvent"), "index": encoded(0), "value": json.RawMessage(`{"id":"legacy-0","time":"2024-01-02T09:00","title":"A"}`)})
	got = merge3([]byte(old), deskWith(t, []byte(old), set("pet", "owl")), named, 2, 1)
	expect(t, got, map[string]string{"events": `[{"id":"legacy-1","time":"2024-01-02T10:00","title":"B"}]`, "pet": `"owl"`})
}

func TestMergeMovesReviewsWithTheirCards(t *testing.T) {
	card := func(i int, q string) fields {
		return fields{"kind": encoded("AddCard"), "index": encoded(i), "value": encoded([]string{"My revision", q, "a"})}
	}
	grade := func(id int, days, at int64) fields {
		return fields{"kind": encoded("GradeCard"), "name": encoded(fmt.Sprint(id)), "value": encoded(map[string]int64{"days": days, "due": at + days*86400000})}
	}
	base := deskWith(t, newDesk(mergeDay), card(0, "shared"), grade(7, 1, 1000))
	mine := deskWith(t, base, card(1, "mac"), grade(8, 2, 5000), grade(7, 2, 9000))
	theirs := deskWith(t, base, card(1, "kindle"), card(2, "mac"), grade(8, 4, 6000), grade(7, 1, 2000))
	// Whichever side is newer, each review must stay with its own card and the
	// later grading of a shared card must win.
	for _, times := range [][2]int64{{2, 1}, {1, 2}} {
		m := parts(t, merge3(base, mine, theirs, times[0], times[1]))
		var cards [][]string
		var reviews map[string]map[string]int64
		deskDecode(m["extra"], &cards)
		deskDecode(m["reviews"], &reviews)
		found := map[string]int64{}
		for i, c := range cards {
			found[c[1]] = reviews[fmt.Sprint(i+7)]["due"]
		}
		if len(cards) != 3 || found["shared"] != 9000+2*86400000 || found["mac"] != 5000+2*86400000 || found["kindle"] != 6000+4*86400000 {
			t.Fatal(times, cards, reviews)
		}
	}
}

func TestMergeCountsOneTimerOnce(t *testing.T) {
	end := mergeDay.UnixMilli()
	start := timerOp("Start", end, 1500, 25, true, "")
	sample := fields{"kind": encoded("SampleClock"), "value": encoded(end)}
	finish := timerOp("Finish", 0, 0, 25, false, "2024-01-01")
	running := deskWith(t, newDesk(mergeDay), start)
	mine := deskWith(t, running, sample, finish)
	theirs := deskWith(t, running, sample, finish)
	expect(t, merge3(running, mine, theirs, 1, 2), map[string]string{"history": `{"2024-01-01":25}`, "count": "1", "end": "0"})
	// The Kindle finished it and completed another one on its own.
	again := deskWith(t, theirs, timerOp("Reset", 0, 1500, 25, true, ""), start, finish)
	expect(t, merge3(running, mine, again, 2, 1), map[string]string{"history": `{"2024-01-01":50}`, "count": "2"})
	// Two timers that were started apart both count.
	apart := newDesk(mergeDay)
	one := deskWith(t, apart, start, sample, finish)
	expect(t, merge3(apart, one, one, 1, 2), map[string]string{"history": `{"2024-01-01":25}`})
	two := deskWith(t, one, set("pet", "owl"))
	expect(t, merge3(apart, one, two, 1, 2), map[string]string{"history": `{"2024-01-01":50}`, "count": "2"})
	// One side paused it. The other never saw that and finished.
	paused := deskWith(t, running, timerOp("Pause", 0, 600, 25, true, ""))
	expect(t, merge3(running, paused, theirs, 2, 1), map[string]string{"history": `{"2024-01-01":25}`, "left": "600"})
}

func TestMergeAcrossMidnight(t *testing.T) {
	plan := fields{"kind": encoded("PlanTomorrow"), "value": json.RawMessage(`{"date":"2024-01-02","tasks":["New","","",""]}`)}
	next := fields{"kind": encoded("NextDay"), "value": encoded("2024-01-02")}
	tick := fields{"kind": encoded("SetDone"), "index": encoded(0), "value": encoded(true), "day": encoded("2024-01-01")}
	base := deskWith(t, newDesk(mergeDay), plan)
	rolledOver := deskWith(t, base, next, set("pet", "owl"))
	asleep := deskWith(t, base, tick, set("theme", "press"))
	for _, times := range [][2]int64{{1, 2}, {2, 1}} {
		expect(t, merge3(base, rolledOver, asleep, times[0], times[1]), map[string]string{
			"day": `"2024-01-02"`, "tasks": `["New","","",""]`, "done": `[]`, "count": "0", "pet": `"owl"`, "theme": `"press"`})
	}
	// A plan written on the sleeping side after the other rolled over.
	late := deskWith(t, base, fields{"kind": encoded("PlanTomorrow"), "value": json.RawMessage(`{"date":"2024-01-02","tasks":["Later","","",""]}`)})
	expect(t, merge3(base, rolledOver, late, 2, 1), map[string]string{"tasks": `["Later","","",""]`})
	both := deskWith(t, base, next)
	expect(t, merge3(base, both, both, 1, 1), map[string]string{"tasks": `["New","","",""]`})
}

func TestMergeDesksThatNeverMet(t *testing.T) {
	add := fields{"kind": encoded("AddEvent"), "index": encoded(0), "value": eventRow(1)}
	mine := deskWith(t, newDesk(mergeDay), add, set("theme", "press"), fields{"kind": encoded("SaveNote"), "name": encoded("2024-01-01"), "value": encoded("a")})
	theirs := deskWith(t, newDesk(mergeDay), add, set("pet", "owl"))
	// The Kindle's choices win, whichever desk was saved last, unless it is unused.
	expect(t, mergeMeeting(nil, mine, newDesk(mergeDay), at(1), at(2), true).State, map[string]string{"theme": `"press"`})
	got := mergeMeeting(nil, mine, theirs, at(2), at(1), true).State
	expect(t, got, map[string]string{"events": string(encoded([]json.RawMessage{eventRow(1)})), "theme": `"pixel"`, "pet": `"owl"`, "journal": `{"2024-01-01":"a"}`})
	long := strings.Repeat("x", 1400)
	note := func(text string) json.RawMessage {
		return deskWith(t, newDesk(mergeDay), fields{"kind": encoded("SaveNote"), "name": encoded("2024-01-01"), "value": encoded(text)})
	}
	got2 := mergeDesks(newDesk(mergeDay), note(long), note(strings.Repeat("y", 1400)), at(2), at(1))
	if len(got2.Left) != 1 || got2.Left[0].Text != strings.Repeat("y", 1400) || !validDesk(got2.State) || !strings.Contains(string(got2.State), long) {
		t.Fatal("a shortened note must be reported")
	}
}

// randomEdit draws from everything a page or the command line can do.
func randomEdit(rng *rand.Rand, state json.RawMessage, unique *int) json.RawMessage {
	var m fields
	deskDecode(state, &m)
	*unique++
	n := *unique
	choose := func(list ...string) string { return list[rng.Intn(len(list))] }
	var op fields
	events, quotes, cards := rowsOf(m["events"]), rowsOf(m["myQuotes"]), rowsOf(m["extra"])
	switch rng.Intn(16) {
	case 0:
		op = set("theme", choose("quiet", "press", "clean", "pixel", "auto"))
	case 1:
		op = set("pet", choose("cat", "rabbit", "owl"))
	case 2:
		op = set("view", choose("desk", "simple", "clock", "photo"))
	case 3:
		op = fields{"kind": encoded("SetPriority"), "index": encoded(rng.Intn(4)), "value": encoded(fmt.Sprint("task ", n)), "day": m["day"]}
	case 4:
		op = fields{"kind": encoded("SetDone"), "index": encoded(rng.Intn(4)), "value": encoded(rng.Intn(2) == 0), "day": m["day"]}
	case 5:
		op = fields{"kind": encoded("AddEvent"), "index": encoded(rng.Intn(len(events) + 1)), "value": eventRow(n)}
	case 6:
		if len(events) > 0 {
			i := rng.Intn(len(events))
			op = fields{"kind": encoded("RemoveEvent"), "index": encoded(i), "value": events[i]}
		}
	case 7:
		op = fields{"kind": encoded("AddQuote"), "value": quoteRow(n)}
	case 8:
		if len(quotes) > 0 {
			op = fields{"kind": encoded("RemoveQuote"), "name": encoded(rowID(quotes[rng.Intn(len(quotes))]))}
		}
	case 9:
		op = fields{"kind": encoded("AddCard"), "index": encoded(len(cards)), "value": encoded([]string{"My revision", fmt.Sprint("card ", n), ""})}
	case 10:
		days := int64(rng.Intn(3))
		after := int64(600000) // as the page does it
		if days > 0 {
			after = days * 86400000
		}
		op = fields{"kind": encoded("GradeCard"), "name": encoded(fmt.Sprint(rng.Intn(7 + len(cards)))), "value": encoded(map[string]int64{"days": days, "due": int64(n)*1000 + after})}
	case 11:
		op = fields{"kind": encoded("SaveNote"), "name": encoded(fmt.Sprintf("2024-01-%02d", 1+rng.Intn(3))), "value": encoded(fmt.Sprint("note ", n, "."))}
	case 12:
		op = fields{"kind": encoded("SaveDraft"), "name": encoded("card"), "value": json.RawMessage(`{"q":"x","a":""}`)}
	case 13:
		from, _ := deskString(m["day"])
		day, _ := time.Parse(time.DateOnly, from)
		if rng.Intn(4) == 0 && day.Year() == 2024 {
			op = fields{"kind": encoded("NextDay"), "value": encoded(day.AddDate(0, 0, 1).Format(time.DateOnly))}
		} else {
			op = fields{"kind": encoded("PlanTomorrow"), "value": encoded(map[string]any{"date": day.AddDate(0, 0, 1).Format(time.DateOnly), "tasks": []string{fmt.Sprint("plan ", n), "", "", ""}})}
		}
	case 14:
		op = timerOp("Reset", 0, 1500, 25, true, "")
	default:
		if end := integer(m["end"]); end == 0 && integer(m["left"]) > 0 {
			op = timerOp("Start", mergeDay.UnixMilli()+int64(n), int(integer(m["left"])), int(integer(m["duration"])), true, "")
		} else if end > 0 {
			next, ok := applyEdits(state, []fields{{"kind": encoded("SampleClock"), "value": encoded(end)},
				timerOp("Finish", 0, 0, int(integer(m["duration"])), false, "2024-01-01")})
			if ok {
				return next
			}
		}
	}
	if op == nil {
		return state
	}
	if next, ok := applyEdits(state, []fields{op}); ok {
		return next
	}
	return state
}

func TestMergeProperties(t *testing.T) {
	for seed := int64(0); seed < 500; seed++ {
		rng := rand.New(rand.NewSource(seed))
		unique := 0
		base := json.RawMessage(newDesk(mergeDay))
		for i := rng.Intn(20); i > 0; i-- {
			base = randomEdit(rng, base, &unique)
		}
		mine, theirs := base, base
		for i := rng.Intn(12); i > 0; i-- {
			mine = randomEdit(rng, mine, &unique)
		}
		for i := rng.Intn(12); i > 0; i-- {
			theirs = randomEdit(rng, theirs, &unique)
		}
		a, b := int64(rng.Intn(3)), int64(rng.Intn(3))
		for _, from := range []json.RawMessage{base, nil} {
			x, y := merge3(from, mine, theirs, a, b), merge3(from, theirs, mine, b, a)
			if !validDesk(x) || !validDesk(y) {
				t.Fatal(seed, "invalid", string(x))
			}
			if shared(x).ID != shared(y).ID {
				t.Fatalf("seed %d: sides disagree\n%s\n%s", seed, shared(x).State, shared(y).State)
			}
			var own, kept fields
			deskDecode(mine, &own)
			deskDecode(x, &kept)
			if !same(own["drafts"], kept["drafts"]) || !same(own["lastTrustedMs"], kept["lastTrustedMs"]) {
				t.Fatal(seed, "device fields moved")
			}
		}
		// Applying the answer to the desk it came from must change nothing.
		merged := merge3(base, mine, theirs, a, b)
		if again := merge3(mine, mine, merged, b, a); shared(again).ID != shared(merged).ID {
			t.Fatalf("seed %d: answer not adopted\n%s\n%s\n%s", seed, shared(mine).State, shared(again).State, shared(merged).State)
		}
		if alone := merge3(base, base, theirs, b, a); shared(alone).ID != shared(theirs).ID {
			t.Fatalf("seed %d: a one-sided edit changed\n%s\n%s", seed, shared(alone).State, shared(theirs).State)
		}
	}
}

func TestConcurrentPlanFields(t *testing.T) {
	plan := func(tasks ...string) fields {
		return fields{"kind": encoded("PlanTomorrow"), "value": encoded(fields{
			"date": encoded("2024-01-02"), "tasks": encoded(tasks),
		})}
	}
	base := deskWith(t, newDesk(mergeDay), plan("A", "B", "C", "D"))
	older := deskWith(t, base, plan("old", "second", "C", "D"))
	newer := deskWith(t, base, plan("new", "B", "third", ""))
	got := mergeDesks(base, older, newer, at(1), at(2))
	expect(t, got.State, map[string]string{"tomorrow": `{"date":"2024-01-02","tasks":["new","second","third",""]}`})
	if len(got.Left) != 1 || got.Left[0].Kind != "priority" || got.Left[0].Text != "old" {
		t.Fatal(got.Left)
	}
}

func TestEditAnOlderPlan(t *testing.T) {
	// A pre-upgrade log only knows when the entire plan was written.
	const day = "2024-01-02"
	base := newDesk(mergeDay)
	old := deskWith(t, base, planFor(day, "Read"))
	var log editLog
	if !deskDecode(encoded(fields{"desk": encoded(shared(old)), "edits": json.RawMessage(`{"ms":{"tomorrow":10}}`)}), &log) {
		t.Fatal("old log")
	}
	s := syncState{log: log}
	mac := deskWith(t, old, fields{"kind": encoded("PlanTomorrow"), "value": json.RawMessage(`{"date":"2024-01-02","tasks":["Read","Gym","",""]}`)})
	s.note(shared(mac), 30)
	reader := deskWith(t, base, planFor(day, "Write"))
	peer := edits{Ms: map[string]int64{"tomorrow": 20}}
	left := mergeDesks(base, mac, reader, s.log.Edits, peer)
	right := mergeDesks(base, reader, mac, peer, s.log.Edits)
	for _, got := range []merged{left, right} {
		expect(t, got.State, map[string]string{"tomorrow": `{"date":"2024-01-02","tasks":["Write","Gym","",""]}`})
		rolled := got.Edits.rolled(parts(t, got.State), day)
		if rolled.at("task0") != 20 || rolled.at("task1") != 30 {
			t.Error("slot times", rolled.Ms)
		}
		if len(got.Left) != 1 || got.Left[0].Text != "Read" {
			t.Error("recovery", got.Left)
		}
	}
}

// Exercise all four slots together, including mixed-version edit logs.
// Each side writes a given slot at most once, so every nonempty edit must
// appear exactly once in the result or recovery.
func TestPlanSlotProperties(t *testing.T) {
	const day = "2024-01-02"
	plan := func(tasks []string) fields {
		return fields{"kind": encoded("PlanTomorrow"), "value": encoded(fields{"date": encoded(day), "tasks": encoded(tasks)})}
	}
	start := []string{"A", "B", "C", "D"}
	base := deskWith(t, newDesk(mergeDay), plan(start))
	rng := rand.New(rand.NewSource(531984))
	rounds, _ := strconv.Atoi(os.Getenv("SYNC_ROUNDS"))
	rounds = max(100, rounds)
	for round := 0; round < rounds; round++ {
		var pair [2]syncState
		for i := range pair {
			pair[i].log = editLog{Desk: shared(base), Edits: edits{Ms: map[string]int64{"tomorrow": 1}}}
		}
		values := [2][]string{append([]string(nil), start...), append([]string(nil), start...)}
		want := append([]string(nil), start...)
		typed := map[string]int{}
		for n, k := range rng.Perm(8)[:1+rng.Intn(8)] {
			side, slot := k/4, k%4
			text := fmt.Sprint("edit ", k)
			if rng.Intn(4) == 0 {
				text = ""
			} else {
				typed[text]++
			}
			want[slot], values[side][slot] = text, text
			pair[side].note(shared(deskWith(t, base, plan(values[side]))), int64(n+2))
		}
		rolls := rng.Intn(4)
		for i := range pair {
			if rolls&(1<<i) != 0 {
				pair[i].note(shared(deskWith(t, pair[i].log.Desk.State, rollTo(day))), 100)
			}
		}
		a, b := pair[0].log, pair[1].log
		got := mergeDesks(base, a.Desk.State, b.Desk.State, a.Edits, b.Edits)
		back := mergeDesks(base, b.Desk.State, a.Desk.State, b.Edits, a.Edits)
		if !same(got.State, back.State) || !same(encoded(got.Left), encoded(back.Left)) {
			t.Fatal(round, "merge order")
		}
		adopted := mergeDesks(b.Desk.State, b.Desk.State, got.State, b.Edits, got.Edits)
		if !same(adopted.State, got.State) || len(adopted.Left) != 0 {
			t.Fatal(round, "answer did not settle")
		}
		if rolls == 0 {
			got.State = deskWith(t, got.State, rollTo(day))
		}
		expect(t, got.State, map[string]string{"tasks": string(encoded(want))})
		for _, text := range want {
			if text != "" {
				delete(typed, text)
			}
		}
		for _, item := range got.Left {
			typed[item.Text]--
		}
		for text, count := range typed {
			if count != 0 {
				t.Fatal(round, "lost or repeated text", text, count)
			}
		}
	}
	t.Logf("%d plan rounds checked in both orders", rounds)
}
