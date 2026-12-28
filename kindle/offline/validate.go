package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"time"
)

// Manifest v1 reserves IDs 0 through 6 regardless of presentation order.
// Personal IDs use their immutable append ordinal plus this fixed offset.
const firstPersonalCard = 7

func validDesk(raw []byte) bool { return checkDesk(raw, false) }

// Only previously saved desks may contain the two early local draft fields.
// Marks for the calendars and events that the desk leaves out.
var hiddenMarks = regexp.MustCompile(`^([ce][0-9a-f]{8}( [ce][0-9a-f]{8})*)?$`)

func checkDesk(raw []byte, legacy bool) bool {
	var m map[string]json.RawMessage
	if !deskDecode(raw, &m) {
		return false
	}
	for k := range m {
		switch k {
		case "tasks", "day", "done", "duration", "left", "count", "history", "journal", "events", "reviews", "extra", "theme", "pet",
			"tomorrow", "end", "rest", "localSelected", "pixelDefaultApplied", "fixed", "face", "format", "rotation", "quote", "quoteStep", "drafts", "sun", "solar", "clockHold", "lastTrustedMs",
			"awake", "view", "wallpaper", "wallpapers", "quotePick", "myQuotes", "follow", "followed",
			"step0", "step1", "step2", "step3", "nowIndex", "keepGoing", "captures", "restartDay", "pins", "cardSources", "slot", "dial", "digits", "hide", archiveFeature:
		default:
			return false
		}
	}
	for _, k := range []string{"tasks", "day", "done", "duration", "left", "count", "history", "journal", "events", "reviews", "extra", "theme", "pet"} {
		if _, ok := m[k]; !ok {
			return false
		}
	}

	var duration int64
	if !deskDecode(m["duration"], &duration) || duration < 1 || duration > maxMinutes {
		return false
	}
	var left int64
	if !deskDecode(m["left"], &left) || left < 0 || left > duration*60 {
		return false
	}
	var count int64
	if !deskDecode(m["count"], &count) || count < 0 || count > 1000000 {
		return false
	}
	var extra []json.RawMessage
	if !deskDecode(m["extra"], &extra) || !deskDateRaw(m["day"]) || !deskTasks(m["tasks"]) || !deskDone(m["done"]) ||
		!deskHistory(m["history"]) || !deskJournal(m["journal"]) ||
		!deskEvents(m["events"]) || !deskReviews(m["reviews"], firstPersonalCard+len(extra)) || !deskExtra(m["extra"]) ||
		!deskChoice("theme", m["theme"]) ||
		!deskChoice("pet", m["pet"]) {
		return false
	}

	if r, ok := m["awake"]; ok && !deskEnum(r, "auto", "always") {
		return false
	}
	if r, ok := m["solar"]; ok {
		var point []json.RawMessage
		var lat, lon int
		if !deskDecode(r, &point) || len(point) != 2 || !deskDecode(point[0], &lat) || !deskDecode(point[1], &lon) || lat < -900 || lat > 900 || lon < -1800 || lon > 1800 {
			return false
		}
	}
	if r, ok := m["sun"]; ok && !validDaylight(r) {
		return false
	}
	if r, ok := m["drafts"]; ok && !validDraftMap(r, legacy) {
		return false
	}
	if r, ok := m["tomorrow"]; ok && !deskTomorrow(r) {
		return false
	}
	if r, ok := m["lastTrustedMs"]; ok {
		var stamp int64
		if !deskDecode(r, &stamp) || stamp < 0 || stamp >= 253402300800000 {
			return false
		}
	}
	if r, ok := m["end"]; ok {
		var n int64
		if !deskDecode(r, &n) || n < 0 || n >= 253402300800000 {
			return false
		}
	}
	for _, k := range []string{"rest", "localSelected", "pixelDefaultApplied", "fixed", "clockHold"} {
		if r, ok := m[k]; ok {
			var b bool
			if !deskDecode(r, &b) {
				return false
			}
		}
	}
	if r, ok := m["face"]; ok && !deskEnum(r, "digital", "analogue", "both") {
		return false
	}
	if r, ok := m["slot"]; ok && !deskEnum(r, "timer", "calendar", "auto") {
		return false
	}
	if r, ok := m["dial"]; ok && !deskEnum(r, "classic", "numbers", "roman", "railway", "dots", "minimal", "night") {
		return false
	}
	if r, ok := m["digits"]; ok && !deskEnum(r, "plain", "flip", "segment", "pixel") {
		return false
	}
	if r, ok := m["hide"]; ok {
		list, text := deskString(r)
		if !text || !hiddenMarks.MatchString(list) || len(list) > maxHidden*10 {
			return false
		}
	}
	if r, ok := m["format"]; ok && !deskEnum(r, "12", "24") {
		return false
	}
	if r, ok := m["rotation"]; ok && !deskEnum(r, "portrait", "left", "right") {
		return false
	}
	if r, ok := m["quote"]; ok && !deskEnum(r, "off", "mix", "start", "focus", "steady", "hard", "mine", "pick") {
		return false
	}
	if r, ok := m["quoteStep"]; ok {
		var n int64
		if !deskDecode(r, &n) || n < 0 || n > 9999 {
			return false
		}
	}
	if raw := m[archiveFeature]; raw != nil && !validArchived(raw) {
		return false
	}
	if raw := m["captures"]; raw != nil && !listed(raw, maxCaptures, validCapture) {
		return false
	}
	return validFollow(m, duration) && validLooks(m) && validNow(m) && validNotes(m, len(extra))
}

func deskDecode(r json.RawMessage, v any) bool {
	r = bytes.TrimSpace(r)
	return len(r) > 0 && !bytes.Equal(r, []byte("null")) && json.Unmarshal(r, v) == nil
}

func deskString(r json.RawMessage) (string, bool) {
	var s string
	ok := deskDecode(r, &s)
	return s, ok
}

func deskEnum(r json.RawMessage, vals ...string) bool {
	s, ok := deskString(r)
	if !ok {
		return false
	}
	for _, v := range vals {
		if s == v {
			return true
		}
	}
	return false
}

func deskBoundedString(r json.RawMessage, max int) bool {
	s, ok := deskString(r)
	return ok && deskUTF16Len(s) <= max
}

func deskUTF16Len(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func deskDate(s string) bool {
	if len(s) != 10 {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func deskDateTime(s string) bool {
	if len(s) != 16 {
		return false
	}
	_, err := time.Parse("2006-01-02T15:04", s)
	return err == nil
}

func deskDateRaw(r json.RawMessage) bool {
	s, ok := deskString(r)
	return ok && deskDate(s)
}

func deskTasks(r json.RawMessage) bool {
	var a []json.RawMessage
	if !deskDecode(r, &a) || len(a) != 4 {
		return false
	}
	for _, x := range a {
		if !deskBoundedString(x, 56) {
			return false
		}
	}
	return true
}

func deskDone(r json.RawMessage) bool {
	var a []json.RawMessage
	if !deskDecode(r, &a) || len(a) > 4 {
		return false
	}
	for _, x := range a {
		switch string(bytes.TrimSpace(x)) {
		case "true", "false", "null":
		default:
			return false
		}
	}
	return true
}

func deskHistory(r json.RawMessage) bool {
	var m map[string]json.RawMessage
	if !deskDecode(r, &m) {
		return false
	}
	for k, v := range m {
		var n int64
		if !deskDate(k) || !deskDecode(v, &n) || n < 0 || n > 1000000 {
			return false
		}
	}
	return true
}

func deskJournal(r json.RawMessage) bool {
	var m map[string]json.RawMessage
	if !deskDecode(r, &m) {
		return false
	}
	for k, v := range m {
		if !deskDate(k) || !deskBoundedString(v, maxNote) {
			return false
		}
	}
	return true
}

var eventID = regexp.MustCompile("^[0-9a-f]{32}$")
var importedID = regexp.MustCompile("^legacy-(0|[1-9][0-9]{0,7})$")

func deskEvents(r json.RawMessage) bool {
	var a []json.RawMessage
	if !deskDecode(r, &a) {
		return false
	}
	seen := make(map[string]bool)
	for _, x := range a {
		var o map[string]json.RawMessage
		if !deskDecode(x, &o) {
			return false
		}
		if raw, exists := o["id"]; exists {
			id, ok := deskString(raw)
			if len(o) != 3 || !ok || (!eventID.MatchString(id) && !importedID.MatchString(id)) || seen[id] {
				return false
			}
			seen[id] = true
		} else if len(o) != 2 {
			return false
		}
		tm, ok := o["time"]
		if !ok {
			return false
		}
		title, ok := o["title"]
		if !ok {
			return false
		}
		s, ok := deskString(tm)
		if !ok || !deskDateTime(s) || !deskBoundedString(title, 60) {
			return false
		}
	}
	return len(seen) == 0 || len(seen) == len(a)
}

func deskReviews(r json.RawMessage, limit int) bool {
	var m map[string]json.RawMessage
	if !deskDecode(r, &m) {
		return false
	}
	for k, x := range m {
		var o map[string]json.RawMessage
		index, err := strconv.Atoi(k)
		if err != nil || index < 0 || index >= limit || strconv.Itoa(index) != k || !deskDecode(x, &o) || len(o) != 2 {
			return false
		}
		daysRaw, ok := o["days"]
		if !ok {
			return false
		}
		dueRaw, ok := o["due"]
		if !ok {
			return false
		}
		var days, due int64
		if !deskDecode(daysRaw, &days) || days < 0 || days > 90 || !deskDecode(dueRaw, &due) || due < 0 || due >= 253402300800000 {
			return false
		}
	}
	return true
}

func deskExtra(r json.RawMessage) bool {
	var a []json.RawMessage
	if !deskDecode(r, &a) {
		return false
	}
	for _, x := range a {
		var t []json.RawMessage
		if !deskDecode(x, &t) || len(t) != 3 {
			return false
		}
		if !deskBoundedString(t[0], 60) || !deskBoundedString(t[1], 180) || !deskBoundedString(t[2], 500) {
			return false
		}
	}
	return true
}

func deskTomorrow(r json.RawMessage) bool {
	var o map[string]json.RawMessage
	if !deskDecode(r, &o) || len(o) != 2 {
		return false
	}
	d, ok := o["date"]
	if !ok {
		return false
	}
	t, ok := o["tasks"]
	return ok && deskDateRaw(d) && deskTasks(t)
}

func validDrafts(raw json.RawMessage) bool { return validDraftMap(raw, false) }

func validDraftMap(raw json.RawMessage, local bool) bool {
	var drafts map[string]json.RawMessage
	if !deskDecode(raw, &drafts) {
		return false
	}
	for k, v := range drafts {
		var fields map[string]json.RawMessage
		if !deskDecode(v, &fields) {
			return false
		}
		switch k {
		case "plan":
			for _, key := range []string{"wasTasks", "seenTasks"} {
				if tasks, ok := fields[key]; ok {
					if !deskTasks(tasks) {
						return false
					}
					delete(fields, key)
				}
			}
			if was, ok := fields["was"]; ok {
				// The note this draft was started from.
				if !deskBoundedString(was, 1500) {
					return false
				}
				delete(fields, "was")
			}
			if len(fields) != 3 || !deskDateRaw(fields["day"]) || !deskBoundedString(fields["notes"], 1500) || !deskTasks(fields["tasks"]) {
				return false
			}
		case "quote":
			if !local || len(fields) != 2 || !deskBoundedString(fields["quoteText"], 160) || !deskBoundedString(fields["quoteBy"], 60) {
				return false
			}
		case "solar":
			if !local || len(fields) != 2 || !deskBoundedString(fields["sunLatitude"], 12) || !deskBoundedString(fields["sunLongitude"], 12) {
				return false
			}
		case "welcome":
			if len(fields) != 1 || !deskBoundedString(fields["text"], 56) {
				return false
			}
		case "park":
			if next, ok := fields["next"]; ok {
				if !deskBoundedString(next, 280) {
					return false
				}
				delete(fields, "next")
			}
			if len(fields) != 1 || !deskBoundedString(fields["text"], 280) {
				return false
			}
		case "card":
			if len(fields) != 2 || !deskBoundedString(fields["q"], 180) || !deskBoundedString(fields["a"], 500) {
				return false
			}
		case "event":
			if len(fields) != 3 || !deskBoundedString(fields["when"], 10) || !deskBoundedString(fields["hour"], 5) || !deskBoundedString(fields["title"], 60) {
				return false
			}
		case "task0", "task1", "task2", "task3":
			if len(fields) != 2 || !deskDateRaw(fields["day"]) || !deskBoundedString(fields["value"], 56) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func validDaylight(raw []byte) bool {
	var daily map[string][]string
	if !deskDecode(raw, &daily) || len(daily) != 3 {
		return false
	}
	days := daily["time"]
	if len(days) < 1 || len(days) > 7 {
		return false
	}
	for _, key := range []string{"sunrise", "sunset"} {
		rows := daily[key]
		if len(rows) != len(days) {
			return false
		}
		for i, day := range days {
			if !deskDate(day) || !deskDateTime(rows[i]) || rows[i][:10] != day {
				return false
			}
		}
	}
	return true
}
