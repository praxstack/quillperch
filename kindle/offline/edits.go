package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// maxDesk is the largest desk an edit may make.
const maxDesk = 4 << 20

// All edits run against one private copy. A failed operation discards the
// complete transaction, including any draft deletions and timer settlement.
func applyEdits(raw []byte, ops []fields) ([]byte, bool) {
	next, _, ok := prepareEdits(raw, ops)
	return next, ok
}
func prepareEdits(raw []byte, ops []fields) ([]byte, []string, bool) {
	var state fields
	if !deskDecode(raw, &state) {
		return nil, nil, false
	}
	var ticks []string
	for i, op := range ops {
		if deskEnum(op["kind"], "NextDay") {
			ticks = tickIDs(state)
		}
		if deskEnum(op["kind"], "IdentifyEvents") &&
			(i+1 == len(ops) || !deskEnum(ops[i+1]["kind"], "AddEvent", "RemoveEvent")) {
			return nil, nil, false
		}
		if !state.edit(op) {
			return nil, nil, false
		}
	}
	if deskEnum(state["awake"], "auto") {
		delete(state, "awake")
	}
	next, err := json.Marshal(state)
	// Sync can join two full desks into one past the limit. It may still shrink.
	return next, ticks, err == nil && len(next) <= max(maxDesk, len(raw)-1) && validDesk(next)
}

// turnDay does what turnDay in now.js does. The plan comes first, then whatever
// was left unfinished takes the empty places and the rest is parked.
func (s fields) turnDay(from, day string) {
	var plan struct {
		Date  string
		Tasks []string
	}
	due := deskDecode(s["tomorrow"], &plan) && plan.Date != "" && plan.Date <= day
	var next [4]string
	if due {
		copy(next[:], plan.Tasks)
		delete(s, "tomorrow")
	}
	var tasks []*string
	var done []*bool
	deskDecode(s["tasks"], &tasks)
	deskDecode(s["done"], &done)
	var left []string
	for i, task := range tasks {
		if i > 3 || task == nil || strings.TrimSpace(*task) == "" || (i < len(done) && done[i] != nil && *done[i]) {
			continue
		}
		if !due {
			next[i] = *task
		} else if !slices.Contains(next[:], *task) {
			left = append(left, *task)
		}
	}
	// A next step stays with its task.
	steps := map[string]json.RawMessage{}
	for i, task := range tasks {
		if i > 3 || task == nil || *task == "" || (i < len(done) && done[i] != nil && *done[i]) || steps[*task] != nil {
			continue
		}
		if row := stepOf(s[stepKeys[i]]); row.Task == *task && row.Text != "" {
			steps[*task] = s[stepKeys[i]]
		}
	}
	for _, task := range left {
		if free := slices.Index(next[:], ""); free >= 0 {
			next[free] = task
			continue
		}
		at, _ := time.Parse(time.DateOnly, from)
		text := task
		if steps[task] != nil {
			text += " · Next: " + stepOf(steps[task]).Text
		}
		row := capture{ID: parkedID(from + "\n" + task), Text: lineBreaks.ReplaceAllString(text, " "), At: at.UnixMilli()}
		var rows []capture
		deskDecode(s["captures"], &rows)
		if !slices.ContainsFunc(rows, func(old capture) bool { return old.ID == row.ID }) {
			if !s.editCapture(fields{"kind": encoded("AddCapture"), "value": encoded(row)}, true) {
				s.noteUnfinished(from, day, task)
			}
		}
	}
	for i, task := range next {
		if task != "" && steps[task] != nil {
			s[stepKeys[i]] = steps[task]
		}
	}
	s["tasks"] = encoded(next)
	s["day"] = encoded(day)
	s["done"] = json.RawMessage("[]")
	s["count"] = encoded(0)
}

// Every parked thought is still open. The day's note keeps the task, or the
// new day's note when that one is full.
func (s fields) noteUnfinished(from, day, task string) {
	journal := map[string]string{}
	deskDecode(s["journal"], &journal)
	line := "Unfinished: " + task
	for _, date := range []string{from, day} {
		note := journal[date]
		if strings.Contains("\n"+note+"\n", "\n"+line+"\n") {
			return
		}
		if deskUTF16Len(note)+deskUTF16Len(line) >= 1500 {
			continue
		}
		if note != "" {
			note += "\n"
		}
		journal[date] = note + line
		s["journal"] = encoded(journal)
		return
	}
}

func stepOf(raw json.RawMessage) (row struct{ Task, Text string }) {
	deskDecode(raw, &row)
	return row
}

var lineBreaks = regexp.MustCompile(`[\r\n\x00]+`)

// parkedID gives one thought one name, so two devices that turned the same day
// apart do not list it twice.
func parkedID(text string) string {
	id := ""
	for n := uint32(0); n < 4; n++ {
		h := 2166136261 + n
		for _, unit := range utf16.Encode([]rune(text)) {
			h = (h ^ uint32(unit)) * 16777619
		}
		id += fmt.Sprintf("%08x", h)
	}
	return id
}

func encoded(v any) json.RawMessage { b, _ := json.Marshal(v); return b }
func (s fields) edit(op fields) bool {
	kind, _ := deskString(op["kind"])
	name, _ := deskString(op["name"])
	value := op["value"]
	switch kind {
	case "RestartShown":
		if !op.exact("kind", "value") || !same(value, s["day"]) {
			return false
		}
		s["restartDay"] = value
	case "SetNext":
		return s.setNext(op)
	case "AddCapture", "DoneCapture":
		return s.editCapture(op, kind == "AddCapture")
	case "SetPreference":
		if !op.exact("kind", "name", "value") || !deskEnum(op["name"], "pet", "theme", "format", "face", "fixed", "rotation", "quote", "quoteStep", "pixelDefaultApplied", "solar", "awake", "view", "nowIndex", "wallpaper", "quotePick", "slot", "dial", "digits", "hide") {
			return false
		}
		if name == "solar" && bytes.Equal(canonicalState(value), []byte("[]")) {
			delete(s, name)
		} else {
			s[name] = value
		}
	case "SetPriority", "SetDone":
		var index int
		if !op.exact("kind", "index", "value", "day") || !deskDecode(op["index"], &index) || index < 0 || index > 3 || !bytes.Equal(op["day"], s["day"]) {
			return false
		}
		key := "tasks"
		if kind == "SetDone" {
			key = "done"
			var done bool
			if !deskDecode(value, &done) {
				return false
			}
		} else if !deskBoundedString(value, 56) {
			return false
		}
		var list []json.RawMessage
		if !deskDecode(s[key], &list) {
			return false
		}
		for len(list) <= index {
			list = append(list, json.RawMessage("null"))
		}
		list[index] = value
		s[key] = encoded(list)
	case "NextDay":
		from, _ := deskString(s["day"])
		day, _ := deskString(value)
		if !op.exact("kind", "value") || !deskDate(day) || day <= from {
			return false
		}
		s.turnDay(from, day)
	case "PlanTomorrow":
		if !op.exact("kind", "value") || !deskTomorrow(value) {
			return false
		}
		s["tomorrow"] = value
	case "SaveNote", "GradeCard", "SaveDraft", "DiscardDraft":
		key := "drafts"
		if kind == "SaveNote" {
			key = "journal"
		}
		if kind == "GradeCard" {
			key = "reviews"
		}
		entries := fields{}
		if s[key] != nil && !deskDecode(s[key], &entries) {
			return false
		}
		if kind == "DiscardDraft" {
			if !op.exact("kind", "name") || entries[name] == nil {
				return false
			}
			delete(entries, name)
		} else {
			if !op.exact("kind", "name", "value") || name == "" {
				return false
			}
			entries[name] = value
		}
		s[key] = encoded(entries)
	case "IdentifyEvents":
		var events []fields
		if !op.exact("kind") || !deskDecode(s["events"], &events) || len(events) == 0 {
			return false
		}
		for i, event := range events {
			if !event.exact("time", "title") {
				return false
			}
			event["id"] = encoded("legacy-" + strconv.Itoa(i))
		}
		s["events"] = encoded(events)
	case "AddCard", "AddEvent", "RemoveEvent":
		key := "events"
		if kind == "AddCard" {
			key = "extra"
		}
		var list []json.RawMessage
		var index int
		if !op.exact("kind", "index", "value") || !deskDecode(op["index"], &index) || index < 0 || !deskDecode(s[key], &list) || index > len(list) {
			return false
		}
		if kind != "AddCard" {
			var event fields
			if !deskDecode(value, &event) {
				return false
			}
			id, ok := deskString(event["id"])
			if !ok || (kind == "AddEvent" && !eventID.MatchString(id)) {
				return false
			}
		}
		if kind == "RemoveEvent" {
			if index == len(list) || !bytes.Equal(canonicalState(list[index]), canonicalState(value)) {
				return false
			}
			list = append(list[:index], list[index+1:]...)
		} else {
			if key == "extra" && index != len(list) {
				return false
			}
			list = append(list, nil)
			copy(list[index+1:], list[index:])
			list[index] = value
		}
		s[key] = encoded(list)
	case "AddWallpaper", "RemoveWallpaper":
		return s.editRow(op, "wallpapers", kind == "AddWallpaper")
	case "AddQuote", "RemoveQuote":
		return s.editRow(op, "myQuotes", kind == "AddQuote")
	case "SampleClock":
		if !op.exact("kind", "value") {
			return false
		}
		s["lastTrustedMs"] = value
	case "HoldClock":
		var hold bool
		if !op.exact("kind", "value") || !deskDecode(value, &hold) {
			return false
		}
		if hold {
			s["clockHold"] = value
		} else {
			delete(s, "clockHold")
		}
	case "Follow":
		return currentPolicy().Allows("kitestring") && s.follow(op)
	case "Start", "Pause", "Reset", "Finish":
		if kind == "Finish" && op["id"] != nil {
			return currentPolicy().Allows("kitestring") && s.confirm(op)
		}
		return s.timer(op, kind)
	default:
		return false
	}
	return true
}

func (s fields) timer(op fields, kind string) bool {
	var end, oldEnd, remaining, duration, oldDuration, oldLeft, stamp int64
	var rest, selected bool
	if !op.exact("kind", "end", "left", "duration", "localSelected", "rest", "day") ||
		!deskDecode(op["end"], &end) || !deskDecode(op["left"], &remaining) ||
		!deskDecode(op["duration"], &duration) || !deskDecode(op["localSelected"], &selected) ||
		!deskDecode(op["rest"], &rest) ||
		(kind != "Reset" && rest != (string(s["rest"]) == "true")) {
		return false
	}
	deskDecode(s["end"], &oldEnd)
	deskDecode(s["lastTrustedMs"], &stamp)
	deskDecode(s["duration"], &oldDuration)
	deskDecode(s["left"], &oldLeft)
	day, ok := deskString(op["day"])
	if !ok {
		return false
	}
	if kind != "Finish" && day != "" {
		return false
	}
	switch kind {
	case "Start":
		if oldEnd != 0 || remaining != oldLeft || duration != oldDuration || remaining <= 0 || end <= 0 || !selected || s["clockHold"] != nil {
			return false
		}
	case "Pause":
		if oldEnd <= 0 || end != 0 || duration != oldDuration || remaining < 1 || remaining > oldLeft || !selected {
			return false
		}
	case "Reset":
		if end != 0 || remaining != duration*60 || !selected {
			return false
		}
		delete(s, "follow")
		delete(s, "keepGoing")
	case "Finish":
		if oldEnd <= 0 || end != 0 || duration != oldDuration || remaining != 0 || selected || stamp < oldEnd || s["clockHold"] != nil {
			return false
		}
		if s["follow"] != nil {
			// The page may end a mirrored block. It may not count it.
			if day != "" {
				return false
			}
			s.endFollow(oldEnd)
		} else if rest {
			if day != "" {
				return false
			}
		} else if !s.earn(day, duration) {
			return false
		} else if duration == 5 {
			s["keepGoing"] = encoded(true)
		}
	}
	for _, k := range []string{"end", "duration", "left", "localSelected", "rest"} {
		s[k] = op[k]
	}
	return true
}
