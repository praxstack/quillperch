package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// soak drives two real desks over the pinned connection and keeps its own
// account of what people did on them. After each run both desks must be alike,
// and everything in the account must be on the desk or in the text set aside.
type soak struct {
	t       *testing.T
	seed    int64
	rng     *rand.Rand
	p       *syncPair
	unique  int
	rounds  int
	rows    map[string]bool   // events, quotes, pictures and cards by name
	notes   map[string]string // whole texts and their day
	values  map[string]string // the newest value of each single setting
	ended   map[int64]int64   // minutes of the desk's own timers that ran out
	mirrors map[string]int64  // minutes of mirrored blocks that were confirmed
	shown   string            // the mirrored block among them that started last
	running int64             // the timer started last, unless touched since
}

func soakNames(state json.RawMessage) map[string]bool {
	var m fields
	deskDecode(state, &m)
	found := map[string]bool{}
	for _, key := range []string{"events", "myQuotes", "wallpapers"} {
		for _, row := range rowsOf(m[key]) {
			found[key+" "+rowID(row)] = true
		}
	}
	for _, card := range rowsOf(m["extra"]) {
		found[string(canonicalState(card))] = true
	}
	return found
}

// soakValues lists settings where the newest edit must win. Reviews go by the
// text of their card.
func soakValues(state json.RawMessage) map[string]string {
	var m fields
	var reviews map[string]json.RawMessage
	var tasks []string
	deskDecode(state, &m)
	deskDecode(m["reviews"], &reviews)
	deskDecode(m["tasks"], &tasks)
	found := map[string]string{}
	for _, key := range []string{"quoteStep", "quotePick", "tomorrow"} {
		if m[key] != nil {
			found[key] = string(canonicalState(m[key]))
		}
	}
	for i, text := range tasks {
		found[taskUnit(i)] = text
	}
	cards := rowsOf(m["extra"])
	for key, value := range reviews {
		n, _ := strconv.Atoi(key)
		if n >= firstPersonalCard {
			key = string(canonicalState(cards[n-firstPersonalCard]))
		}
		found["review "+key] = string(canonicalState(value))
	}
	return found
}

func pictureRow(n int) json.RawMessage {
	return json.RawMessage(fmt.Sprintf(`{"id":"%064x","name":"Picture %d"}`, n, n))
}

// timed picks a timer edit: any length, focus or break. Only the Mac hears from
// the focus app, so only the Mac follows and confirms.
func (s *soak) timed(m fields, n int, mac bool) []fields {
	end, left, minutes := integer(m["end"]), integer(m["left"]), integer(m["duration"])
	rest := string(m["rest"]) == "true"
	op := func(kind string, end, left, minutes int64, rest bool, day string) fields {
		return with(timerOp(kind, end, int(left), int(minutes), kind != "Finish", day), "rest", rest)
	}
	at, length := mergeDay.UnixMilli()+int64(n), []int64{1, 5, 7, 25, 50, 90, 600}[s.rng.Intn(7)]
	choice := s.rng.Intn(10)
	if !mac && choice >= 5 {
		choice -= 5
	}
	switch choice {
	case 0:
		return []fields{op("Reset", 0, length*60, length, s.rng.Intn(3) == 0, "")}
	case 1, 2, 3, 4:
		switch {
		case end > 0 && choice == 1:
			return []fields{op("Pause", 0, max(1, left-int64(s.rng.Intn(50))), minutes, rest, "")}
		case end > 0:
			day := "2024-01-01"
			if rest || m["follow"] != nil {
				day = ""
			}
			return []fields{{"kind": encoded("SampleClock"), "value": encoded(end)}, op("Finish", 0, 0, minutes, rest, day)}
		case left > 0:
			return []fields{op("Start", at, left, minutes, rest, "")}
		}
	case 5, 6:
		id, rest := fmt.Sprint("kite-", n), s.rng.Intn(4) == 0
		left := 1 + s.rng.Int63n(length*60)
		credit := (left + 59) / 60
		if now := m.followed(); now.ID != "" && s.rng.Intn(2) == 0 {
			id, rest, length, left, credit = now.ID, string(m["rest"]) == "true", minutes, max(1, integer(m["left"])), now.Credit
		}
		if rest {
			credit = 0
		}
		if s.rng.Intn(4) == 0 {
			at = 0
		}
		return []fields{followOp(id, at, left, length, rest, credit)}
	default:
		ids := []string{m.followed().ID}
		for _, b := range endedIn(m) {
			ids = append(ids, b.ID)
		}
		return []fields{confirmOp(ids[s.rng.Intn(len(ids))])}
	}
	return nil
}

func (s *soak) edited(state json.RawMessage, met, mac bool) json.RawMessage {
	var m fields
	deskDecode(state, &m)
	s.unique++
	n := s.unique
	var op fields
	if kind := s.rng.Intn(12); kind < 4 {
		// Two desks that never met cannot tell whether minutes are the same.
		if next, ok := applyEdits(state, s.timed(m, n, mac)); ok && met {
			return next
		}
		return state
	}
	switch s.rng.Intn(12) {
	case 0:
		op = set("quoteStep", n)
	case 1:
		op = set("quotePick", fmt.Sprintf("%032x", n))
	case 2, 3:
		op = fields{"kind": encoded("AddQuote"), "value": quoteRow(n)}
	case 4:
		op = fields{"kind": encoded("AddWallpaper"), "value": pictureRow(n)}
	case 5:
		if rows := rowsOf(m["wallpapers"]); len(rows) > 0 {
			op = fields{"kind": encoded("RemoveWallpaper"), "name": encoded(rowID(rows[s.rng.Intn(len(rows))]))}
		}
	case 6, 7:
		text := fmt.Sprintf("note %d.", n) + strings.Repeat("z", []int{0, 700, 1400}[s.rng.Intn(3)])
		op = fields{"kind": encoded("SaveNote"), "name": encoded(fmt.Sprintf("2024-01-%02d", 1+s.rng.Intn(3))), "value": encoded(text)}
	}
	if op != nil {
		if next, ok := applyEdits(state, []fields{op}); ok {
			return next
		}
		return state
	}
	next := randomEdit(s.rng, state, &s.unique)
	var after fields
	deskDecode(next, &after)
	// The fixed cases cover the day and ticks, which follow other rules. Two
	// desks that never met cannot tell whether minutes are the same.
	if !same(m["day"], after["day"]) || !same(m["done"], after["done"]) || (!met && !same(timerOf(m), timerOf(after))) {
		return state
	}
	return next
}

func (s *soak) change(a *app, link *syncState, met bool) {
	if _, err := a.update(func(state json.RawMessage) (json.RawMessage, error) {
		// Two people never edit within the same millisecond here.
		for now := time.Now().UnixMilli(); time.Now().UnixMilli() == now; {
			time.Sleep(50 * time.Microsecond)
		}
		next := s.edited(state, met, a == s.p.mac)
		var x, y fields
		var before, after map[string]string
		deskDecode(state, &x)
		deskDecode(next, &y)
		deskDecode(x["journal"], &before)
		deskDecode(y["journal"], &after)
		was, is := soakNames(state), soakNames(next)
		for name := range is {
			if !was[name] {
				s.rows[name] = true
			}
		}
		for name := range was {
			if !is[name] {
				delete(s.rows, name)
			}
		}
		for text, day := range s.notes {
			if strings.Contains(before[day], text) && !strings.Contains(after[day], text) {
				delete(s.notes, text)
			}
		}
		for day, text := range after {
			if before[day] != text {
				s.notes[text] = day
			}
		}
		old := soakValues(state)
		for key, value := range soakValues(next) {
			if old[key] != value {
				s.values[key] = value
			}
		}
		counted := map[string]bool{}
		for _, b := range endedIn(x) {
			counted[b.ID] = b.Counted
		}
		for _, b := range endedIn(y) {
			if b.Counted && !counted[b.ID] {
				s.mirrors[b.ID] = b.Credit
			}
		}
		if !same(timerOf(x), timerOf(y)) {
			end, next := integer(x["end"]), integer(y["end"])
			own := end > 0 && x["follow"] == nil && string(x["rest"]) != "true"
			if own && next != end && !same(x["history"], y["history"]) {
				s.ended[end] = integer(x["duration"])
			}
			// A timer that ran out on one device says nothing about another
			// one started since.
			if next != 0 || !ranOut(x, y) || s.running == end {
				s.running, s.shown = next, y.followed().ID
			}
		}
		return next, nil
	}); err != nil {
		s.t.Fatal(s.seed, err)
	}
	// The desk watches its own saves like this while it runs.
	link.observe()
	link.remember()
}

func (s *soak) either(met bool) {
	if s.rng.Intn(2) == 0 {
		s.change(s.p.mac, s.p.hub.s, met)
	} else {
		s.change(s.p.reader, s.p.twin.s, met)
	}
}

func (s *soak) check() {
	desk := s.p.meet().State
	aside := ""
	for _, a := range []*app{s.p.mac, s.p.reader} {
		for _, name := range a.keptNames() {
			items, err := a.readKept(name)
			if err != nil {
				s.t.Error(s.seed, "unreadable", name)
			}
			for _, item := range items {
				aside += item.Kind + " " + item.Text + "\n"
			}
		}
	}
	var m fields
	var journal map[string]string
	var history map[string]int64
	deskDecode(desk, &m)
	deskDecode(m["journal"], &journal)
	deskDecode(m["history"], &history)
	got := soakNames(desk)
	for name := range s.rows {
		words := ""
		if n, err := strconv.ParseInt(name[strings.LastIndex(name, " ")+1:], 16, 64); err == nil {
			words = map[string]string{"myQuotes": "quote Quote ", "wallpapers": "wallpaper Picture "}[strings.Fields(name)[0]] + strconv.FormatInt(n, 10) + "\n"
		}
		if !got[name] && (words == "" || !strings.Contains(aside, words)) {
			s.t.Errorf("seed %d lost %s", s.seed, name)
		}
	}
	for name := range got {
		if !s.rows[name] {
			s.t.Errorf("seed %d brought back %s", s.seed, name)
		}
	}
	for text, day := range s.notes {
		if !strings.Contains(journal[day], text) && !strings.Contains(aside, text) {
			s.t.Errorf("seed %d lost a note: %.12s", s.seed, text)
		}
	}
	values := soakValues(desk)
	for key, value := range s.values {
		if values[key] != value {
			s.t.Errorf("seed %d: %s is %s, the newest edit was %s", s.seed, key, values[key], value)
		}
	}
	total := int64(0)
	for _, minutes := range s.ended {
		total += minutes
	}
	for _, minutes := range s.mirrors {
		total += minutes
	}
	soakBlocks.Add(int64(len(s.mirrors)))
	if history["2024-01-01"] != total {
		s.t.Errorf("seed %d: %d minutes, expected %d", s.seed, history["2024-01-01"], total)
	}
	if _, done := s.mirrors[s.shown]; s.running != 0 && !done && integer(m["end"]) != s.running {
		s.t.Errorf("seed %d: the timer started last is gone", s.seed)
	}
}

var soakBlocks atomic.Int64

func (s *soak) run() {
	start := json.RawMessage(newDesk(mergeDay))
	s.rows, s.notes, s.values, s.ended = map[string]bool{}, map[string]string{}, map[string]string{}, map[int64]int64{}
	s.mirrors = map[string]int64{}
	if s.rng.Intn(2) == 0 {
		// Both lists begin close to their limits.
		var m fields
		deskDecode(start, &m)
		quotes, pictures := []json.RawMessage{}, []json.RawMessage{}
		for i := s.rng.Intn(5) + maxQuotes - 4; i > 0; i-- {
			s.unique++
			quotes = append(quotes, quoteRow(s.unique))
		}
		for i := s.rng.Intn(5) + maxWallpapers - 4; i > 0; i-- {
			s.unique++
			pictures = append(pictures, pictureRow(s.unique))
		}
		m["myQuotes"], m["wallpapers"] = encoded(quotes), encoded(pictures)
		start = encoded(m)
		s.rows = soakNames(start)
	}
	s.p = newSyncPair(s.t, start, start)
	defer func() { s.p.stopHub() }()
	if s.rng.Intn(3) == 0 {
		// A first meeting of two desks in use. Deleting from a list both
		// happen to have cannot be told from never having had it.
		if len(s.rows) == 0 {
			for i := s.rng.Intn(12); i > 0; i-- {
				s.either(false)
			}
		}
	}
	s.p.meet()
	for step := 0; step < 80; step++ {
		switch n := s.rng.Intn(10); {
		case n < 5:
			s.either(true)
		case n == 5 && s.rng.Intn(3) == 0:
			s.p.restartHub()
		case n == 6 && s.rng.Intn(3) == 0:
			s.p.restartTwin()
		default:
			lose := s.rng.Intn(2) == 0
			s.p.twin.loseReply = func() bool {
				for i := s.rng.Intn(3); i > 0; i-- {
					s.either(true)
				}
				return lose
			}
			_ = s.p.twin.round(context.Background())
			s.rounds++
		}
	}
	s.check()
	s.overnight()
}

// End each seed with a collision in one random slot and an independent edit
// in another. Check every new text, including the one that lost the collision.
func (s *soak) overnight() {
	const day = "2024-01-02"
	p := s.p
	base := p.desk(p.mac).State
	m := parts(s.t, base)
	want, done := tasksOf(m)
	yesterday := append([]string(nil), want...)
	var plan struct{ Tasks []string }
	if deskDecode(m["tomorrow"], &plan) {
		want = plan.Tasks
	}
	a, b := p.mac, p.reader
	if s.rng.Intn(2) == 0 {
		a, b = b, a
	}
	i := s.rng.Intn(4)
	j := (i + 1 + s.rng.Intn(3)) % 4
	put := func(side *app, slot int, text string) {
		tasks := append([]string(nil), want...)
		tasks[slot] = text
		p.put(side, fields{"kind": encoded("PlanTomorrow"), "value": encoded(fields{"date": encoded(day), "tasks": encoded(tasks)})})
	}
	old := fmt.Sprint("first ", s.seed)
	put(a, i, old)
	want[i] = fmt.Sprint("second ", s.seed)
	put(b, i, want[i])
	newer := want[i]
	want[i], want[j] = old, fmt.Sprint("other ", s.seed)
	put(a, j, want[j])
	want[i] = newer
	for k, text := range yesterday {
		if text == "" || done[k] || slices.Contains(want, text) {
			continue
		}
		if free := slices.Index(want, ""); free >= 0 {
			want[free] = text
		}
	}
	rolls := 1 + s.rng.Intn(3)
	if rolls&1 != 0 {
		p.put(a, rollTo(day))
	}
	if rolls&2 != 0 {
		p.put(b, rollTo(day))
	}
	x, ax, err := p.hub.s.observe()
	if err != nil {
		s.t.Fatal(err)
	}
	y, by, err := p.twin.s.observe()
	if err != nil {
		s.t.Fatal(err)
	}
	reverse := mergeDesks(base, y.State, x.State, by, ax)
	got := p.meet()
	if shared(reverse.State).ID != got.ID || p.meet().ID != got.ID {
		s.t.Fatalf("seed %d: order or repeat changed desk", s.seed)
	}
	expect(s.t, got.State, map[string]string{"tasks": string(encoded(want))})
	for _, side := range []*app{a, b} {
		checkPriorityRecovery(s.t, side, day, old)
	}
}

// SYNC_ROUNDS sets how many exchanges to run and SYNC_SEED where to begin.
func TestSyncSoak(t *testing.T) {
	wanted, first := 100, 1
	if n, err := strconv.Atoi(os.Getenv("SYNC_ROUNDS")); err == nil {
		wanted = n
	}
	if n, err := strconv.Atoi(os.Getenv("SYNC_SEED")); err == nil {
		first = n
	}
	var rounds, seeds atomic.Int64
	t.Run("seeds", func(t *testing.T) {
		for worker := 0; worker < 4; worker++ {
			t.Run(strconv.Itoa(worker), func(t *testing.T) {
				t.Parallel()
				for !t.Failed() && int(rounds.Load()) < wanted {
					seed := int64(first) + seeds.Add(1) - 1
					s := &soak{t: t, seed: seed, rng: rand.New(rand.NewSource(seed))}
					s.run()
					rounds.Add(int64(s.rounds))
					os.RemoveAll(filepath.Dir(s.p.macDir))
					os.RemoveAll(filepath.Dir(s.p.rDir))
				}
			})
		}
	})
	t.Logf("%d exchanges over %d seeds, %d mirrored blocks counted", rounds.Load(), seeds.Load(), soakBlocks.Load())
}
