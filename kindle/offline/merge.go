package main

import (
	"encoding/json"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Two devices edit copies of one desk. mergeDesks combines them against the last
// desk both sides held. It never looks at which side is "mine" to decide,
// so both devices would compute the same result.

// These describe one device: half-typed text and how far its clock is trusted.
var localFields = []string{"drafts", "lastTrustedMs", "clockHold"}
var timerFields = []string{"end", "duration", "left", "localSelected", "rest", "follow", "keepGoing"}

// A synced desk without its device fields, in one canonical spelling.
type deskCopy struct {
	ID    string          `json:"id"`
	State json.RawMessage `json:"state,omitempty"`
}

func shared(raw json.RawMessage) deskCopy {
	var m fields
	if !deskDecode(raw, &m) {
		return deskCopy{}
	}
	for _, key := range localFields {
		delete(m, key)
	}
	state := canonicalState(encoded(m))
	return deskCopy{fingerprint(state), state}
}

// overlay puts the shared fields of next on a device's own desk.
func overlay(own, next json.RawMessage) json.RawMessage {
	var a, b fields
	if !deskDecode(own, &a) || !deskDecode(next, &b) {
		return nil
	}
	for _, key := range localFields {
		delete(b, key)
		if a[key] != nil {
			b[key] = a[key]
		}
	}
	if deskEnum(b["awake"], "auto") {
		delete(b, "awake")
	}
	return encoded(b)
}

// edits says when a person last changed each part of a desk. A merge compares
// parts, never whole desks: a new pet must not carry an old theme with it. The
// empty name stands for every part without a time of its own.
type edits struct {
	Ms map[string]int64 `json:"ms"`
	// Ended names the timers this desk saw end, by their planned end. True
	// means the minutes were counted.
	Ended map[string]bool `json:"ended,omitempty"`
	// Cut names the timers a person stopped on this desk before their planned
	// end. The other device may let such a timer run out without knowing.
	Cut map[string]bool `json:"cut,omitempty"`
	// For is the day each priority was written for. One planned for today
	// replaces whatever is left from yesterday, whenever that was written.
	For map[string]string `json:"for,omitempty"`
}

func (e edits) at(unit string) int64 {
	if ms, ok := e.Ms[unit]; ok {
		return ms
	}
	// Older logs and peers timed the whole plan.
	if strings.HasPrefix(unit, "plan") {
		return e.at("tomorrow")
	}
	return e.Ms[""]
}

func (e edits) copied() edits {
	next := edits{map[string]int64{}, map[string]bool{}, map[string]bool{}, map[string]string{}}
	for unit, ms := range e.Ms {
		next.Ms[unit] = ms
	}
	for end, counted := range e.Ended {
		next.Ended[end] = counted
	}
	for end := range e.Cut {
		next.Cut[end] = true
	}
	for unit, day := range e.For {
		next.For[unit] = day
	}
	return next
}

// rolled follows a desk to a later day. Priorities that come from its plan were
// written when the plan was.
func (e edits) rolled(side fields, day string) edits {
	next := e.copied()
	var plan struct{ Date string }
	if from, _ := deskString(side["day"]); from < day && deskDecode(side["tomorrow"], &plan) && plan.Date <= day {
		for i := 0; i < 4; i++ {
			next.Ms[taskUnit(i)], next.For[taskUnit(i)] = e.at(planUnit(i)), plan.Date
		}
	}
	return next
}

// moved translates the times to a clock that runs ahead by ms.
func (e edits) moved(ms int64) edits {
	next := e.copied()
	for unit := range next.Ms {
		next.Ms[unit] += ms
	}
	return next
}

// ended keeps the newest few. Only a timer both desks shared matters.
func (e edits) ended(end int64, counted bool) {
	key := strconv.FormatInt(end, 10)
	e.Ended[key] = counted || e.Ended[key]
	newestEnds(e.Ended)
}

func newestEnds(ends map[string]bool) {
	for len(ends) > 16 {
		oldest := ""
		for k := range ends {
			if oldest == "" || len(k) < len(oldest) || (len(k) == len(oldest) && k < oldest) {
				oldest = k
			}
		}
		delete(ends, oldest)
	}
}

// alike reports whether equal desks are equal because nothing differs. Each
// device may also have finished a timer of its own, with the same result.
func (e edits) alike(other edits) bool {
	more := func(x, y edits) bool {
		for end, counted := range x.Ended {
			if counted && !y.Ended[end] {
				return true
			}
		}
		return false
	}
	return !more(e, other) || !more(other, e)
}

// units splits a desk into the parts that change together: the timer, each
// priority with its tick, and every other field.
func units(side fields) map[string]json.RawMessage {
	// Auto has an edit time even though it takes no space in the desk.
	parts := map[string]json.RawMessage{"timer": timerOf(side), "awake": encoded("auto")}
	for key, value := range side {
		if key != "tasks" && key != "done" && !slices.Contains(timerFields, key) {
			parts[key] = value
		}
	}
	text, done := tasksOf(side)
	for i := range text {
		parts[taskUnit(i)] = encoded([]any{text[i], done[i]})
	}
	var plan struct{ Tasks []string }
	if deskDecode(side["tomorrow"], &plan) {
		for i, task := range plan.Tasks {
			parts[planUnit(i)] = encoded(task)
		}
	}
	return parts
}

func planUnit(i int) string { return "plan" + strconv.Itoa(i) }

func taskUnit(i int) string { return "task" + strconv.Itoa(i) }

func timerOf(side fields) json.RawMessage {
	values := fields{}
	for _, key := range timerFields {
		if side[key] != nil {
			values[key] = side[key]
		}
	}
	return encoded(values)
}

func tasksOf(side fields) ([]string, []bool) {
	text, done := make([]string, 4), []bool{}
	deskDecode(side["tasks"], &text)
	deskDecode(side["done"], &done)
	for len(done) < 4 {
		done = append(done, false)
	}
	return text, done
}

// leftover is text the merged desk had no room for. It is kept beside the desk
// and shown to the person.
type leftover struct {
	Kind string `json:"kind"` // note, priority, quote, wallpaper or desk
	Day  string `json:"day,omitempty"`
	Text string `json:"text,omitempty"`
	By   string `json:"by,omitempty"`
}

type merged struct {
	State        json.RawMessage
	Edits        edits
	Left         []leftover
	CapturesFull bool
	Old          oldYears // days that left the desk and must be stored first
}

// mergeDesks returns a valid desk holding the edits of both sides and the
// device fields of mine. Without a base nothing counts as deleted, and an empty
// value never replaces a filled one.
func mergeDesks(base, mine, theirs json.RawMessage, a, b edits) merged {
	return mergeCopies(base, mine, theirs, a, b, false, true, false)
}

// takeAnswer puts the Mac's answer into the desk it was made for. The Mac has
// already weighed the minutes of both sides, so its total stands even when it
// is lower.
func takeAnswer(own, answer json.RawMessage, a, b edits) merged {
	return mergeCopies(own, own, answer, a, b, false, true, true)
}

// mergeMeeting can also join desks that never met. Nobody can say which of them
// changed last, so theirs, the Kindle's, wins, unless nobody used it yet.
func mergeMeeting(base, mine, theirs json.RawMessage, a, b edits, never bool) merged {
	return mergeCopies(base, mine, theirs, a, b, never, false, false)
}

// Previews and source card text are published only by the Mac. Reviews
// and personal cards are shared in both directions.
func mergeCopies(base, mine, theirs json.RawMessage, a, b edits, never, fromMac, answer bool) merged {
	own, other := shared(mine), shared(theirs)
	result := a.copied()
	for end, counted := range b.Ended {
		ms, _ := strconv.ParseInt(end, 10, 64)
		result.ended(ms, counted)
	}
	for end := range b.Cut {
		result.Cut[end] = true
	}
	newestEnds(result.Cut)
	if own.ID == other.ID && a.alike(b) {
		for unit := range b.Ms {
			result.Ms[unit] = max(a.at(unit), b.at(unit))
		}
		return merged{State: mine, Edits: result}
	}
	m := merger{first: len(base) == 0, never: never, answer: answer, whenA: a, whenB: b, tie: string(own.State) > string(other.State)}
	if m.first {
		base = newDesk(time.Unix(0, 0).UTC())
	}
	if !deskDecode(shared(base).State, &m.base) || !deskDecode(own.State, &m.a) || !deskDecode(other.State, &m.b) {
		return merged{State: mine, Edits: result, Left: []leftover{{Kind: "desk"}}}
	}
	m.mac = m.a
	if fromMac {
		m.mac = m.b
	}
	m.unused = never && unused(m.b)
	// Days that one side archived are gone from its desk, not deleted. Leave
	// them out on both sides, and hand over what either still had.
	old, last := oldYears{}, max(archivedTo(m.a), archivedTo(m.b))
	if last != "" {
		before := m.base.takeOld(last)
		old.join(m.a.takeOld(last).editedFrom(before))
		old.join(m.b.takeOld(last).editedFrom(before))
	}
	out := m.run()
	if last != "" {
		out[archiveFeature] = encoded(last)
	}
	state := overlay(mine, encoded(out))
	if !validDesk(state) {
		// Unreachable for valid input. Keep one whole desk, never a broken one.
		return merged{State: mine, Edits: result, Left: []leftover{{Kind: "desk"}}}
	}
	// A value keeps the time of the edit that made it.
	x, y := units(m.a), units(m.b)
	for unit, value := range units(out) {
		from := m.whenA
		if !m.leads(unit) {
			from = m.whenB
		}
		if same(value, x[unit]) != same(value, y[unit]) {
			from = m.whenA
			if same(value, y[unit]) {
				from = m.whenB
			}
		}
		result.Ms[unit] = from.at(unit)
		if never {
			// Agreed from now on, so it beats a copy of unknown age.
			result.Ms[unit] = max(result.Ms[unit], 1)
		}
		if day := from.For[unit]; day != "" {
			result.For[unit] = day
		}
	}
	return merged{state, result, m.left, m.capturesFull, old}
}

type merger struct {
	base, a, b, mac fields
	whenA, whenB    edits
	first, tie      bool
	never           bool // the devices never met
	unused          bool // and nobody used side b
	answer          bool // side b already holds the minutes of both
	left            []leftover
	capturesFull    bool
	parked          bool // only the turn of the day began a parked list
	turned          bool // the day turned since the devices last met
	old             fields
	over            []string // thoughts whose priority is finished or back
}

// unused reports whether a desk is still as it was made.
func unused(side fields) bool {
	var fresh fields
	deskDecode(newDesk(time.Unix(0, 0).UTC()), &fresh)
	fresh["day"] = side["day"]
	return shared(encoded(side)).ID == shared(encoded(fresh)).ID
}

// blank is a value that says nothing.
func blank(raw json.RawMessage) bool {
	switch string(canonicalState(raw)) {
	case "", "null", `""`, "[]", "{}":
		return true
	}
	return false
}

// leads reports whether side a changed this part last.
func (m *merger) leads(unit string) bool {
	if m.never {
		return m.unused
	}
	if p, q := m.whenA.For[unit], m.whenB.For[unit]; p != "" && q != "" && p != q {
		return p > q
	}
	x, y := m.whenA.at(unit), m.whenB.at(unit)
	return x > y || (x == y && m.tie)
}

// order puts the side that changed this part last in front.
func (m *merger) order(unit string) (newer, older fields) {
	if m.leads(unit) {
		return m.a, m.b
	}
	return m.b, m.a
}

func same(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return string(canonicalState(a)) == string(canonicalState(b))
}

func pick(base, newer, older json.RawMessage) json.RawMessage {
	if same(newer, base) {
		return older
	}
	return newer
}

func (m *merger) run() fields {
	// Compare desks on the same day. A rollover is a pure function of the desk,
	// so replaying it on the side that slept changes nothing else.
	last := ""
	for _, side := range []fields{m.a, m.b} {
		if day, _ := deskString(side["day"]); day > last {
			last = day
		}
	}
	unrolled := m.base
	m.base = rolled(m.base, last)
	from, _ := deskString(unrolled["day"])
	m.old, m.turned = unrolled, !m.first && from < last
	m.parked = unrolled["captures"] == nil && m.base["captures"] != nil
	m.whenA, m.whenB = m.whenA.rolled(m.a, last), m.whenB.rolled(m.b, last)
	m.a, m.b = rolled(m.a, last), rolled(m.b, last)

	out := fields{}
	keys := map[string]bool{}
	for _, side := range []fields{m.base, m.a, m.b} {
		for key := range side {
			keys[key] = true
		}
	}
	for key := range keys {
		newer, older := m.order(key)
		value := pick(m.base[key], newer[key], older[key])
		known := m.never || m.whenA.at(key) != m.whenB.at(key)
		if m.first && ((known && !blank(newer[key])) || (blank(value) && newer[key] != nil)) {
			value = newer[key]
		}
		if m.first && blank(value) && older[key] != nil {
			value = older[key]
		}
		if value != nil {
			out[key] = value
		}
	}
	m.timer(out)
	newer, older := m.order("followed")
	mergeEnded(out, newer, older)
	m.tasks(out)
	m.mergeNow(out)
	m.plan(out)
	m.minutes(out, unrolled)
	m.notes(out)
	m.cards(out)
	if keys["pins"] {
		delete(out, "pins")
		if m.mac["pins"] != nil {
			out["pins"] = m.mac["pins"]
		}
	}
	m.events(out)
	if keys["wallpapers"] {
		m.list(out, "wallpapers", "wallpaper", "wallpaper", maxWallpapers)
	}
	if keys["myQuotes"] {
		m.list(out, "myQuotes", "quotePick", "quote", maxQuotes)
	}
	return out
}

// list merges rows up to a limit. Rows both sides already had stay, and so does
// the one on show. The last additions of the older side make room, and each of
// them is reported.
func (m *merger) list(out fields, key, chosen, kind string, limit int) {
	newer, older := m.order(key)
	rows := m.rows(rowsOf(m.base[key]), rowsOf(newer[key]), rowsOf(older[key]))
	// New rows are only ever added at the end, and neither side is over the
	// limit alone, so this ends before it reaches a row both had.
	show, _ := deskString(out[chosen])
	for i := len(rows) - 1; i >= 0 && len(rows) > limit; i-- {
		if rowID(rows[i]) == show {
			continue
		}
		var row struct{ Name, Text, By string }
		deskDecode(rows[i], &row)
		m.left = append(m.left, leftover{Kind: kind, Text: row.Name + row.Text, By: row.By})
		rows = slices.Delete(rows, i, i+1)
	}
	out[key] = encoded(rows)
}

func rolled(side fields, day string) fields {
	next := fields{}
	for key, value := range side {
		next[key] = value
	}
	if from, _ := deskString(side["day"]); from < day {
		next.edit(fields{"kind": encoded("NextDay"), "value": encoded(day)})
	}
	return next
}

func (m *merger) timer(out fields) {
	newer, older := m.order("timer")
	before := timerOf(m.base)
	// The timer they shared runs out by itself on both devices. That is not a
	// choice, so it never undoes a pause or a new timer made on the other one.
	// Between desks that never met, a running timer beats one nobody touched.
	when := m.whenB
	if m.leads("timer") {
		when = m.whenA
	}
	_, touched := when.Ms["timer"]
	from := newer
	if m.never {
		if idle(newer) && !idle(older) {
			from = older
		}
	} else if end := integer(older["end"]); !m.first && integer(newer["end"]) == 0 && end != 0 && end != integer(m.base["end"]) {
		// An offline stop cannot refer to a different block started elsewhere.
		from = older
	} else if same(timerOf(newer), before) || (m.first && !touched && integer(newer["end"]) == 0 && integer(older["end"]) != 0) ||
		(!m.first && ranOut(m.base, newer) && !same(timerOf(older), before)) {
		from = older
	}
	for _, key := range timerFields {
		delete(out, key)
		if from[key] != nil {
			out[key] = from[key]
		}
	}
}

// idle is a timer nobody has set, or one that ended.
func idle(side fields) bool {
	return integer(side["end"]) == 0 && (integer(side["left"]) == 0 || string(side["localSelected"]) != "true")
}

// ranOut reports whether the timer in before reached its end by itself.
func ranOut(before, after fields) bool {
	return integer(before["end"]) > 0 && integer(after["end"]) == 0 && integer(after["left"]) == 0 &&
		integer(after["duration"]) == integer(before["duration"])
}

func integer(raw json.RawMessage) int64 {
	var n int64
	deskDecode(raw, &n)
	return n
}

// A tick belongs to the text beside it. A renamed priority keeps the tick of
// the side that renamed it.
func (m *merger) tasks(out fields) {
	names, ticks := make([]string, 4), make([]bool, 4)
	carried := m.carriedOver()
	defer func() { m.over = carried.over(out) }()
	before, ticked := carried.without(m.base)
	for i := range names {
		newer, older := m.order(taskUnit(i))
		text, done := carried.without(newer)
		other, theirs := carried.without(older)
		if (text[i] == other[i] && done[i] == ticked[i]) || (text[i] != other[i] && text[i] == before[i]) {
			text, done = other, theirs
		} else if !m.first && other[i] != "" && other[i] != before[i] && other[i] != text[i] {
			day, _ := deskString(out["day"])
			lost := leftover{Kind: "priority", Day: day, Text: other[i]}
			if !carried.replaced(i, older) {
				if !m.turned || !theirs[i] {
					m.left = append(m.left, lost)
				}
			} else {
				carried[i].now, carried[i].did = other[i], theirs[i]
			}
		}
		names[i], ticks[i] = text[i], done[i]
	}
	day, _ := deskString(out["day"])
	m.left = append(m.left, carried.place(names, ticks, day)...)
	out["tasks"] = encoded(names)
	// Keep a spelling one side already uses, so a one-sided edit stays as is.
	out["done"] = encoded(ticks)
	first, second := m.order("done")
	if same(first["done"], m.base["done"]) {
		first, second = second, first
	}
	for _, side := range []fields{second, first} {
		if _, done := tasksOf(side); slices.Equal(done, ticks) {
			out["done"] = side["done"]
		}
	}
}

// carry is one unfinished priority of yesterday. A new day can put it in a
// different place on each device, so it is merged by its words.
type carry struct {
	text, now  string // now is what replaced it
	at         int    // its place where the devices agree, or -1
	keep, tick bool
	gone       bool   // finished, cleared or replaced on one device
	did        bool   // whether now is ticked, which says nothing about text
	id         string // of the thought it became where there was no room
}
type carries []carry

// carriedOver lists what the turn of the day carried, by yesterday's place. It
// is empty when the day did not turn since the devices last met.
func (m *merger) carriedOver() carries {
	if !m.turned {
		return nil
	}
	old, over := tasksOf(m.old)
	day, _ := deskString(m.old["day"])
	list := make(carries, len(old))
	// Where one device only turned the day, the places on the other count.
	slept := slices.IndexFunc([]fields{m.a, m.b}, func(side fields) bool {
		was, ticks := tasksOf(m.base)
		now, done := tasksOf(side)
		return slices.Equal(was, now) && slices.Equal(ticks, done)
	})
	for i, text := range old {
		if text == "" || over[i] {
			continue
		}
		if slices.Contains(old[:i], text) {
			return nil // two the same cannot be told apart
		}
		row := carry{text: text, at: -1, keep: true, id: parkedID(day + "\n" + text)}
		var places []int
		for _, side := range []fields{m.a, m.b} {
			tasks, done := tasksOf(side)
			if at := slices.Index(tasks, text); at >= 0 {
				places = append(places, at)
				row.tick = row.tick || done[at]
			} else if there := parkedIn(side, row.id); !there || !parkedIn(m.base, row.id) {
				row.keep, row.gone = false, row.gone || !there
			}
		}
		if n := len(places); n > 0 && places[0] == places[n-1] {
			row.at = places[0]
		} else if n > 1 && slept >= 0 {
			row.at = places[1-slept]
		}
		row.keep = len(places) > 0 && (row.keep || row.tick)
		list[i] = row
	}
	return list
}

func parkedIn(side fields, id string) bool {
	var rows []capture
	deskDecode(side["captures"], &rows)
	return slices.ContainsFunc(rows, func(row capture) bool { return row.ID == id && !row.Done })
}

// over lists the thoughts that are no longer open, because their priority was
// finished on one device or has a place again.
func (c carries) over(out fields) (ids []string) {
	names, _ := tasksOf(out)
	for _, row := range c {
		if row.text != "" && (row.gone || row.tick || slices.Contains(names, row.text)) {
			ids = append(ids, row.id)
		}
	}
	return ids
}

// without gives the priorities of a side that were planned or typed.
func (c carries) without(side fields) ([]string, []bool) {
	text, done := tasksOf(side)
	for i := range text {
		if text[i] != "" && slices.ContainsFunc(c, func(row carry) bool { return row.text == text[i] }) {
			text[i], done[i] = "", false
		}
	}
	return text, done
}

// replaced reports whether a side wrote over the priority that stood in place i.
func (c carries) replaced(i int, side fields) bool {
	if i >= len(c) || c[i].text == "" || c[i].keep {
		return false
	}
	text, _ := tasksOf(side)
	return !slices.Contains(text, c[i].text)
}

// place puts the carried priorities where there is room and returns the rest.
func (c carries) place(names []string, ticks []bool, day string) (left []leftover) {
	for _, agreed := range []bool{true, false} {
		for _, row := range c {
			if row.now != "" {
				row = carry{text: row.now, tick: row.did, at: -1, keep: true}
			}
			if !row.keep || slices.Contains(names, row.text) {
				continue
			}
			at := slices.Index(names, "")
			if agreed {
				if row.at < 0 || names[row.at] != "" {
					continue
				}
				at = row.at
			}
			if at < 0 {
				if !row.tick {
					left = append(left, leftover{Kind: "priority", Day: day, Text: row.text})
				}
				continue
			}
			names[at], ticks[at] = row.text, row.tick
		}
	}
	return left
}

// With a shared base, compare each slot separately, including deliberate clears.
// On first pairing, fill empty places and offer the remaining older priorities.
func (m *merger) plan(out fields) {
	type plan struct {
		Date  string   `json:"date"`
		Tasks []string `json:"tasks"`
	}
	newer, older := m.order("tomorrow")
	var a, b plan
	deskDecode(newer["tomorrow"], &a)
	deskDecode(older["tomorrow"], &b)
	if !m.first {
		if a.Date == "" || a.Date != b.Date || same(newer["tomorrow"], older["tomorrow"]) {
			return
		}
		var base plan
		blank := make([]bool, 4)
		if !deskDecode(m.base["tomorrow"], &base) || base.Date != a.Date {
			// The page suggests nothing for ticked work, so an empty place there
			// is no deliberate clear.
			base.Tasks, blank = tasksOf(m.base)
			for _, side := range []fields{m.a, m.b} {
				text, done := tasksOf(side)
				for i := range blank {
					blank[i] = blank[i] || (done[i] && text[i] == base.Tasks[i])
				}
			}
		}
		for i, text := range b.Tasks {
			if m.leads(planUnit(i)) != m.leads("tomorrow") {
				a.Tasks[i], text = text, a.Tasks[i]
			}
			if a.Tasks[i] == base.Tasks[i] || (a.Tasks[i] == "" && blank[i]) {
				a.Tasks[i] = text
			} else if text != "" && text != base.Tasks[i] && text != a.Tasks[i] {
				m.left = append(m.left, leftover{Kind: "priority", Day: a.Date, Text: text})
			}
		}
		out["tomorrow"] = encoded(a)
		return
	}
	filled := func(p plan) bool { return strings.Join(p.Tasks, "") != "" }
	switch {
	case !filled(a) && filled(b):
		a = b
	case a.Date == b.Date:
		for i := range a.Tasks {
			if a.Tasks[i] == "" && i < len(b.Tasks) {
				a.Tasks[i] = b.Tasks[i]
			}
		}
	}
	if a.Date != "" {
		out["tomorrow"] = encoded(a)
	}
	text, _ := tasksOf(out)
	placed := append(text, a.Tasks...)
	lost := b.Tasks
	for i := range text {
		_, side := m.order(taskUnit(i))
		other, _ := tasksOf(side)
		lost = append(lost, other[i])
	}
	for _, task := range lost {
		if task != "" && !slices.Contains(placed, task) {
			placed = append(placed, task)
			m.left = append(m.left, leftover{Kind: "priority", Text: task})
		}
	}
}

// Minutes add up, except when both devices counted the same timer: the one
// that was running in the desk they shared. A timer that one side stopped
// early earns nothing on the side that let it run out.
func (m *merger) minutes(out, base fields) {
	var past, a, b map[string]int64
	deskDecode(m.base["history"], &past)
	deskDecode(m.a["history"], &a)
	deskDecode(m.b["history"], &b)
	combine := func(base, x, y, twice int64) int64 {
		if m.answer {
			return y
		}
		if m.first || x < base || y < base {
			return max(x, y)
		}
		return min(max(x+y-base-twice, x, y), 1000000)
	}
	counted, length := "", integer(base["duration"])
	end := integer(base["end"])
	key := strconv.FormatInt(end, 10)
	// Each device notes how a timer ended. Without a note, equal minutes on the
	// day it ran out are taken for the same timer.
	// A device that counted some other timer since got its minutes from that.
	apart := func(e, other edits) bool {
		if counted, known := e.Ended[key]; known {
			return !counted
		}
		for end, counted := range e.Ended {
			if counted && !other.Ended[end] {
				return true
			}
		}
		return false
	}
	counts := []int64{integer(m.a["count"]), integer(m.b["count"])}
	day, _ := deskString(out["day"])
	// The desk day depends on the device zone, so look one day either side.
	days := []string{}
	for _, shift := range []int64{0, 1, -1} {
		days = append(days, time.UnixMilli(end+shift*86400000).UTC().Format(time.DateOnly))
	}
	if end > 0 && !m.first && !m.answer && string(base["rest"]) != "true" && base["follow"] == nil && integer(m.a["end"]) != end && integer(m.b["end"]) != end {
		// A side that knows of the stop itself has already left the minutes out.
		void := func(stopped, ran edits) bool { return stopped.Cut[key] && ran.Ended[key] && !ran.Cut[key] }
		switch {
		case void(m.whenA, m.whenB):
			unearn(b, past, days, length, day, &counts[1])
		case void(m.whenB, m.whenA):
			unearn(a, past, days, length, day, &counts[0])
		case !apart(m.whenA, m.whenB) && !apart(m.whenB, m.whenA):
			for _, key := range days {
				if a[key]-past[key] >= length && b[key]-past[key] >= length {
					counted = key
					break
				}
			}
		}
	}
	total := map[string]int64{}
	for _, side := range []map[string]int64{a, b} {
		for key := range side {
			if _, kept := b[key]; m.answer && !kept {
				continue
			}
			twice := int64(0)
			if key == counted {
				twice = length
			}
			total[key] = combine(past[key], a[key], b[key], twice)
		}
	}
	out["history"] = encoded(total)
	twice := int64(0)
	if day == counted && counted != "" {
		twice = 1
	}
	out["count"] = encoded(combine(integer(m.base["count"]), counts[0], counts[1], twice))
}

// unearn takes one block off the day that a device counted it on.
func unearn(earned, past map[string]int64, days []string, length int64, today string, count *int64) {
	for _, key := range days {
		if earned[key]-past[key] < length {
			continue
		}
		earned[key] -= length
		if _, before := past[key]; !before && earned[key] == 0 {
			delete(earned, key)
		}
		if key == today && *count > 0 {
			*count--
		}
		return
	}
}

const maxNote = 1500

func (m *merger) notes(out fields) {
	var base, a, b map[string]string
	deskDecode(m.base["journal"], &base)
	newer, older := m.order("journal")
	deskDecode(newer["journal"], &a)
	deskDecode(older["journal"], &b)
	notes := map[string]string{}
	for _, side := range []map[string]string{a, b} {
		for day := range side {
			if _, done := notes[day]; done {
				continue
			}
			x, inA := a[day]
			y, inB := b[day]
			before, known := base[day]
			switch {
			case !inB || (y == before && known):
				notes[day] = x
			case !inA || (x == before && known) || holdsWords(y, x):
				notes[day] = y
			case holdsWords(x, y):
				notes[day] = x
			default:
				if known && before != "" {
					if both := joinNote(before, x, y); deskUTF16Len(both) <= maxNote {
						notes[day] = both
						continue
					}
				}
				room := maxNote - deskUTF16Len(x) - 2
				if deskUTF16Len(y) > room {
					m.left = append(m.left, leftover{Kind: "note", Day: day, Text: y})
					y = shorten(y, room)
				}
				if y != "" {
					x = y + "\n\n" + x
				}
				notes[day] = x
			}
		}
	}
	out["journal"] = encoded(notes)
}

// joinNote puts two edits of one note together. Text that neither side changed
// comes once. Nothing that either side wrote is left out.
func joinNote(before, newer, older string) string {
	from, to, x := changedPart(before, newer)
	start, end, y := changedPart(before, older)
	switch {
	case to <= start && (from < start || to < end):
		return joinLines(before[:from], x, before[to:start], y, before[end:])
	case end <= from && (start < from || end < to):
		return joinLines(before[:start], y, before[end:from], x, before[to:])
	}
	// Both changed the same place, so the newer words follow the older ones.
	first, last := min(from, start), max(to, end)
	x = before[first:from] + x + before[to:last]
	y = before[first:start] + y + before[end:last]
	between := "\n"
	if first == 0 && last == len(before) {
		between = "\n\n"
	}
	head, tail := strings.TrimRightFunc(y, unicode.IsSpace), strings.TrimLeftFunc(x, unicode.IsSpace)
	switch {
	case holdsLines(y, tail):
		x = y
	case holdsLines(x, head):
	default:
		// An answer that was lost is joined again. Its last lines may be the
		// first lines here.
		for at := 0; at < len(head); at++ {
			if (at == 0 || head[at-1] == '\n') && strings.HasPrefix(tail, head[at:]) && lineEdge(tail, len(head)-at) {
				head = strings.TrimRightFunc(head[:at], unicode.IsSpace)
				break
			}
		}
		if head != "" {
			tail = head + between + tail
		}
		x = tail
	}
	return joinLines(before[:first], x, before[last:])
}

// joinLines puts pieces after one another. Each ends at the end of a line in
// the note it comes from. When the other side cut the line break between two,
// it puts one back, so that no two lines run together.
func joinLines(pieces ...string) string {
	all := ""
	for _, piece := range pieces {
		if all != "" && piece != "" && !strings.HasSuffix(all, "\n") && !strings.HasPrefix(piece, "\n") {
			all += "\n"
		}
		all += piece
	}
	return all
}

// lineEdge reports whether a line begins or ends at this place.
func lineEdge(s string, at int) bool {
	return at <= 0 || at >= len(s) || s[at-1] == '\n' || s[at] == '\n'
}

// holdsWords reports whether s has the whole words of text in a row.
func holdsWords(s, text string) bool {
	for at := 0; at <= len(s)-len(text); at++ {
		if s[at:at+len(text)] == text && goesOn(text, s[at:]) {
			if last, _ := utf8.DecodeLastRuneInString(s[:at]); at == 0 || !inWord(last) {
				return true
			}
		}
	}
	return false
}

// holdsLines reports whether the whole lines of text stand together in s.
func holdsLines(s, text string) bool {
	for at := 0; at <= len(s)-len(text); at++ {
		if s[at:at+len(text)] == text && lineEdge(s, at) && lineEdge(s, at+len(text)) {
			return true
		}
	}
	return false
}

// changedPart finds the one stretch of a note, in whole lines, that an edit
// replaced, and what stands there now. A line that both sides changed stays as
// two whole lines, because half a line can lose its meaning.
func changedPart(before, after string) (from, to int, text string) {
	for from < min(len(before), len(after)) && before[from] == after[from] {
		from++
	}
	for !lineEdge(before, from) || !lineEdge(after, from) {
		from--
	}
	same := 0
	for same < min(len(before), len(after))-from && before[len(before)-1-same] == after[len(after)-1-same] {
		same++
	}
	for !lineEdge(before, len(before)-same) || !lineEdge(after, len(after)-same) {
		same--
	}
	return from, len(before) - same, after[from : len(after)-same]
}

func shorten(text string, room int) string {
	used := 1
	for i, r := range text {
		if used += deskUTF16Len(string(r)); used > room {
			if i == 0 {
				return ""
			}
			return text[:i] + "…"
		}
	}
	return text
}

type review struct {
	Days int64 `json:"days"`
	Due  int64 `json:"due"`
}

func (r review) graded() int64 {
	if r.Days == 0 {
		return r.Due - 600000
	}
	return r.Due - r.Days*86400000
}

// Cards are only ever appended and a review names its card by position. Two
// devices can give one position to different cards, so line cards up by their
// text and move each review to wherever its card ends up.
func (m *merger) cards(out fields) {
	inheritCardSources(m.mac, m.a)
	inheritCardSources(m.mac, m.b)
	inheritCardSources(m.mac, m.base)
	first, second := m.order("extra")
	source := first
	cards := rowsOf(first["extra"])
	if same(first["extra"], m.base["extra"]) {
		source = second
		cards = rowsOf(second["extra"])
	}
	spots := map[string][]int{}
	keys := cardKeys(source)
	sources := map[string]int{}
	for i, card := range cards {
		text := cardKey(keys, i, card)
		spots[text] = append(spots[text], i)
	}
	// The second copy of a repeated card matches the second copy elsewhere.
	reviews := func(side fields) map[int]review {
		used := map[string]int{}
		var moved []int
		keys := cardKeys(side)
		for i, card := range rowsOf(side["extra"]) {
			text := cardKey(keys, i, card)
			if used[text] == len(spots[text]) {
				spots[text] = append(spots[text], len(cards))
				cards = append(cards, card)
			}
			index := spots[text][used[text]]
			if id := keys[i]; id != "" {
				sources[id] = index
			}
			moved = append(moved, index)
			used[text]++
		}
		var saved map[string]review
		deskDecode(side["reviews"], &saved)
		placed := map[int]review{}
		for key, value := range saved {
			n, _ := strconv.Atoi(key)
			if n >= firstPersonalCard {
				n = moved[n-firstPersonalCard] + firstPersonalCard
			}
			placed[n] = value
		}
		return placed
	}
	newer, older, base := reviews(first), reviews(second), reviews(m.base)
	result := map[string]review{}
	for _, side := range []map[int]review{newer, older} {
		for n := range side {
			x, inNewer := newer[n]
			y, inOlder := older[n]
			before, known := base[n]
			if !inNewer || (inOlder && ((known && x == before) || (!(known && y == before) && y.graded() > x.graded()))) {
				x = y
			}
			result[strconv.Itoa(n)] = x
		}
	}
	if len(sources) > 0 {
		published := rowsOf(m.mac["extra"])
		for i, id := range cardKeys(m.mac) {
			cards[sources[id]] = published[i]
		}
		out["cardSources"] = encoded(sources)
	}
	out["extra"] = encoded(cards)
	out["reviews"] = encoded(result)
}

func rowsOf(raw json.RawMessage) []json.RawMessage {
	var rows []json.RawMessage
	deskDecode(raw, &rows)
	if rows == nil {
		rows = []json.RawMessage{}
	}
	return rows
}

// Imported events have no ID until the list is first edited. Name them by
// position, exactly as that edit does.
func (m *merger) events(out fields) {
	newer, older := m.order("events")
	sides := [][]json.RawMessage{rowsOf(m.base["events"]), rowsOf(newer["events"]), rowsOf(older["events"])}
	if same(newer["events"], older["events"]) {
		return
	}
	for _, rows := range sides {
		for i, row := range rows {
			var event fields
			deskDecode(row, &event)
			if event["id"] == nil {
				event["id"] = encoded("legacy-" + strconv.Itoa(i))
				rows[i] = encoded(event)
			}
		}
	}
	if m.first {
		sides[2] = distinct(sides[1], sides[2])
	}
	out["events"] = encoded(m.rows(sides[0], sides[1], sides[2]))
}

// Desks that never met can hold the same event under two names, or two events
// under one name.
func distinct(kept, added []json.RawMessage) []json.RawMessage {
	content := func(row json.RawMessage) string {
		var event fields
		deskDecode(row, &event)
		delete(event, "id")
		return string(canonicalState(encoded(event)))
	}
	names, seen := map[string]bool{}, map[string]bool{}
	for _, row := range kept {
		names[rowID(row)] = true
		seen[content(row)] = true
	}
	var rows []json.RawMessage
	for _, row := range added {
		if seen[content(row)] {
			continue
		}
		if names[rowID(row)] {
			var event fields
			deskDecode(row, &event)
			event["id"] = encoded(fingerprint([]byte(rowID(row) + content(row)))[:32])
			row = encoded(event)
		}
		rows = append(rows, row)
	}
	return rows
}

// A row missing from one side was deleted there if both sides once had it.
func (m *merger) rows(base, newer, older []json.RawMessage) []json.RawMessage {
	// Keep the order of the only side that changed.
	if whole := encoded(base); same(encoded(newer), whole) {
		return older
	} else if same(encoded(older), whole) {
		return newer
	}
	index := func(rows []json.RawMessage) map[string]json.RawMessage {
		found := map[string]json.RawMessage{}
		for _, row := range rows {
			found[rowID(row)] = row
		}
		return found
	}
	b, n, o := index(base), index(newer), index(older)
	merged := []json.RawMessage{}
	for _, row := range newer {
		id := rowID(row)
		if o[id] != nil {
			merged = append(merged, pick(b[id], row, o[id]))
		} else if b[id] == nil {
			merged = append(merged, row)
		}
	}
	for _, row := range older {
		if id := rowID(row); n[id] == nil && b[id] == nil {
			merged = append(merged, row)
		}
	}
	return merged
}

// pictures lists the files a desk refers to.
func pictures(raw json.RawMessage) []string {
	var m fields
	deskDecode(raw, &m)
	wanted := map[string]bool{}
	for _, row := range rowsOf(m["wallpapers"]) {
		wanted[rowID(row)] = true
	}
	if id, _ := deskString(m["wallpaper"]); assetID.MatchString(id) {
		wanted[id] = true
	}
	ids := []string{}
	for id := range wanted {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}
