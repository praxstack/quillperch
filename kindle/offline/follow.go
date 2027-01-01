package main

import (
	"encoding/json"
	"slices"
	"time"
)

// A timer has any whole length from 1 to 600 minutes. A block can also come
// from a focus app that the desk mirrors. The desk shows such a block and ends
// it on time, but only that app knows whether it was really finished. So its
// minutes are added by Finish with the block's ID and by nothing else.

const maxMinutes = 600
const maxEnded = 16

// joined is the block on the timer now. Credit is what it will be worth.
type joined struct {
	ID     string `json:"id"`
	Credit int64  `json:"credit"`
}

// endedBlock remembers a mirrored block after it left the timer, so it can be
// counted late but never twice.
type endedBlock struct {
	ID      string `json:"id"`
	End     int64  `json:"end"`
	Credit  int64  `json:"credit"`
	Counted bool   `json:"counted"`
}

func validFollow(m map[string]json.RawMessage, duration int64) bool {
	if raw, ok := m["follow"]; ok {
		var f joined
		var row fields
		if !deskDecode(raw, &row) || !row.exact("id", "credit") || !deskDecode(raw, &f) || !agendaID.MatchString(f.ID) ||
			f.Credit < 0 || f.Credit > duration || (f.Credit > 0 && string(m["rest"]) == "true") {
			return false
		}
	}
	raw, ok := m["followed"]
	if !ok {
		return true
	}
	var rows []fields
	var blocks []endedBlock
	if !deskDecode(raw, &rows) || !deskDecode(raw, &blocks) || len(rows) == 0 || len(rows) > maxEnded {
		return false
	}
	seen := map[string]bool{}
	for i, b := range blocks {
		if !rows[i].exact("id", "end", "credit", "counted") || !agendaID.MatchString(b.ID) || seen[b.ID] ||
			b.End <= 0 || b.End >= 253402300800000 || b.Credit < 0 || b.Credit > maxMinutes {
			return false
		}
		seen[b.ID] = true
	}
	return true
}

func (s fields) followed() joined {
	var f joined
	deskDecode(s["follow"], &f)
	return f
}

func endedIn(s fields) []endedBlock {
	var rows []endedBlock
	deskDecode(s["followed"], &rows)
	return rows
}

func (s fields) keepEnded(rows []endedBlock) {
	delete(s, "followed")
	if rows = rows[max(0, len(rows)-maxEnded):]; len(rows) > 0 {
		s["followed"] = encoded(rows)
	}
}

// expire ends a timer whose time is up. A block of the desk's own is counted.
// A mirrored one waits for its Finish.
func (s fields) expire() {
	end := integer(s["end"])
	if s["follow"] != nil {
		s.endFollow(end)
	} else if string(s["rest"]) != "true" {
		s.earn(deskDay(end), integer(s["duration"]))
	}
	s["end"], s["left"], s["localSelected"] = encoded(0), encoded(0), encoded(false)
}

func (s fields) endFollow(end int64) {
	f, rows := s.followed(), endedIn(s)
	delete(s, "follow")
	if !slices.ContainsFunc(rows, func(b endedBlock) bool { return b.ID == f.ID }) {
		s.keepEnded(append(rows, endedBlock{f.ID, end, f.Credit, false}))
	}
}

func deskDay(ms int64) string {
	return time.UnixMilli(ms).In(deskNow().Location()).Format(time.DateOnly)
}

func (s fields) earn(day string, minutes int64) bool {
	var history map[string]int64
	if !deskDate(day) || !deskDecode(s["history"], &history) {
		return false
	}
	history[day] += minutes
	s["history"] = encoded(history)
	if deskEnum(s["day"], day) {
		s["count"] = encoded(integer(s["count"]) + 1)
	}
	return true
}

// follow shows a block of another focus app, from its start or midway.
func (s fields) follow(op fields) bool {
	delete(s, "keepGoing")
	keys := []string{"kind", "id", "end", "left", "duration", "rest", "credit"}
	var replace, rest bool
	if op["replace"] != nil {
		keys = append(keys, "replace")
		if !deskDecode(op["replace"], &replace) {
			return false
		}
	}
	var end, left, duration, credit int64
	id, _ := deskString(op["id"])
	if !op.exact(keys...) || !agendaID.MatchString(id) || !deskDecode(op["end"], &end) || !deskDecode(op["left"], &left) ||
		!deskDecode(op["duration"], &duration) || !deskDecode(op["rest"], &rest) || !deskDecode(op["credit"], &credit) ||
		end < 0 || duration < 1 || duration > maxMinutes || left < 1 || left > duration*60 || credit < 0 || credit > duration ||
		(rest && credit != 0) || s["clockHold"] != nil {
		return false
	}
	if old := integer(s["end"]); old > 0 && old <= deskNow().UnixMilli() {
		s.expire()
	}
	// A block is worth at most the minutes left when it was first seen, plus
	// any it was given since.
	most, now, rows := (left+59)/60, s.followed(), endedIn(s)
	if now.ID == id {
		most = max(most, now.Credit+max(0, duration-integer(s["duration"])))
		if end != 0 && end == integer(s["end"]) {
			left = min(max(left, integer(s["left"])), duration*60) // the same news again
		}
	} else if integer(s["end"]) > 0 && !replace {
		return false
	}
	if i := slices.IndexFunc(rows, func(b endedBlock) bool { return b.ID == id }); i >= 0 {
		if rows[i].Counted {
			return false
		}
		most += rows[i].Credit
		s.keepEnded(slices.Delete(rows, i, i+1))
	}
	if credit > most {
		return false
	}
	s["follow"] = encoded(joined{id, credit})
	s["end"], s["left"], s["duration"], s["rest"], s["localSelected"] = encoded(end), encoded(left), encoded(duration), encoded(rest), encoded(true)
	return true
}

// confirm is Finish with an ID: the other app says the block was completed.
// Saying it again changes nothing.
func (s fields) confirm(op fields) bool {
	id, _ := deskString(op["id"])
	if !op.exact("kind", "id") || id == "" {
		return false
	}
	if s.followed().ID == id {
		if end := integer(s["end"]); end <= 0 || end > deskNow().UnixMilli() {
			return false
		}
		s.expire()
	}
	rows := endedIn(s)
	i := slices.IndexFunc(rows, func(b endedBlock) bool { return b.ID == id })
	if i < 0 {
		return false
	}
	if !rows[i].Counted {
		if rows[i].Credit > 0 && !s.earn(deskDay(rows[i].End), rows[i].Credit) {
			return false
		}
		rows[i].Counted = true
		s.keepEnded(rows)
	}
	return true
}

// mergeEnded joins what two devices know about ended blocks. Counted wins.
func mergeEnded(out, newer, older fields) {
	delete(out, "followed")
	active, rows := out.followed().ID, []endedBlock{}
	for _, b := range append(endedIn(newer), endedIn(older)...) {
		i := slices.IndexFunc(rows, func(r endedBlock) bool { return r.ID == b.ID })
		if i < 0 {
			rows = append(rows, b)
		} else if b.Counted && !rows[i].Counted {
			rows[i] = b
		}
	}
	rows = slices.DeleteFunc(rows, func(b endedBlock) bool { return b.ID == active && !b.Counted })
	slices.SortFunc(rows, func(a, b endedBlock) int {
		if a.End != b.End {
			return int(max(-1, min(1, a.End-b.End)))
		}
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	out.keepEnded(rows)
	if slices.ContainsFunc(rows, func(b endedBlock) bool { return b.ID == active }) {
		// One device still showed a block that was already counted.
		delete(out, "follow")
		out["end"], out["left"], out["localSelected"] = encoded(0), encoded(0), encoded(false)
	}
}

// Desks made before this file know breaks of 5 minutes and focus blocks of 25
// or 50, and refuse a whole document that says anything else. A device that
// reads every timer says so in this header, on each request and each answer.
const timerHeader = "X-Pixel-Timer"
const timerAny = "any"

func timerPart(state json.RawMessage) fields {
	var m, part fields
	deskDecode(state, &m)
	deskDecode(timerOf(m), &part)
	return part
}

func plainTimer(part fields) bool {
	rest := string(part["rest"]) == "true"
	switch integer(part["duration"]) {
	case 5:
		return rest && part["follow"] == nil
	case 25, 50:
		return !rest && part["follow"] == nil
	}
	return false
}

func plainDesk(state json.RawMessage) bool {
	var m fields
	return deskDecode(state, &m) && m["followed"] == nil && plainTimer(timerPart(state))
}

// withheld keeps this desk's timer from a peer that could not read it. The
// peer goes on seeing its own last timer, and every other field is shared.
const awakeHeader = "X-Pixel-Awake"

// withheld describes the timer, fields and choices a peer cannot read.
type withheld struct {
	hideAwake bool
	omit      []string
	choices   []heldChoice
	on        bool
	shown     fields // the timer to send in place of ours, or nil to send ours
}

func (h withheld) held() bool {
	return h.on || h.hideAwake || len(h.omit) > 0 || len(h.choices) > 0
}

// withhold takes the timers the peer is known to have, best first.
func withhold(reads bool, own json.RawMessage, known ...fields) withheld {
	h := withheld{on: !reads && !plainDesk(own)}
	if !h.on || plainTimer(timerPart(own)) {
		return h
	}
	for _, part := range append(known, timerPart(newDesk(time.Unix(0, 0)))) {
		if h.shown == nil && plainTimer(part) {
			h.shown = part
		}
	}
	return h
}

func setTimer(m, part fields) {
	for _, key := range timerFields {
		delete(m, key)
		if part[key] != nil {
			m[key] = part[key]
		}
	}
}

// outgoing is the desk as the peer may see it.
func (h withheld) outgoing(state json.RawMessage) json.RawMessage {
	var m fields
	if !h.held() || !deskDecode(state, &m) {
		return state
	}
	if h.hideAwake {
		delete(m, "awake")
	}
	if h.on {
		delete(m, "followed")
	}
	if h.shown != nil {
		setTimer(m, h.shown)
	}
	h.project(m)
	return encoded(m)
}

// restore puts our timer back after a merge of outgoing desks, unless the peer
// changed its own timer later. Running out is not such a change.
func (h withheld) restore(own json.RawMessage, result merged, mine, theirs edits) merged {
	var a, m fields
	if !h.held() || !deskDecode(own, &a) || !deskDecode(result.State, &m) {
		return result
	}
	if h.hideAwake && a["awake"] != nil {
		m["awake"] = a["awake"]
		result.Edits.Ms["awake"] = mine.at("awake")
	}
	if h.shown != nil && (theirs.at("timer") <= mine.at("timer") || same(timerOf(m), timerOf(h.shown)) || ranOut(h.shown, m)) {
		// This device never ran the peer's timer, so both of them count.
		if end := integer(m["end"]); end > 0 {
			result.Edits.ended(end, false)
		}
		setTimer(m, a)
		result.Edits.Ms["timer"] = mine.at("timer")
	}
	if h.on {
		delete(m, "followed")
		if a["followed"] != nil {
			m["followed"] = a["followed"]
		}
	}
	h.restoreFields(a, m, mine, result.Edits)
	result.State = encoded(m)
	return result
}

func (a *app) setTimerHeld(on bool) {
	if a.timerHeld.Swap(on) != on {
		a.announce()
	}
}

// peerNews is the sync state as the page shows it.
func (a *app) peerNews() string {
	if !currentPolicy().Pairing {
		return "managed"
	}
	status := a.link().status
	if status == nil {
		return ""
	}
	state, _ := status()
	if state == "connected" && a.capturesFull.Load() {
		return "captures"
	}
	if state == "connected" && a.timerHeld.Load() {
		return "timer"
	}
	return state
}
