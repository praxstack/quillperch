package main

import (
	"encoding/json"
	"regexp"
	"strings"
)

// Views, wallpapers and quotes. Pictures live beside the desk as files named by
// their SHA-256. The desk itself holds only names, so every edit stays small.
const maxWallpapers = 24
const maxQuotes = 200

var assetID = regexp.MustCompile("^[0-9a-f]{64}$")
var builtinID = regexp.MustCompile("^builtin:[a-z][a-z0-9-]{0,31}$")
var quoteID = regexp.MustCompile("^([0-9a-f]{32}|[a-z]{2,12}-[0-9]{1,3})$")

func deskView(raw json.RawMessage) bool {
	return deskChoice("view", raw)
}

func validWallpaper(raw json.RawMessage) bool {
	var o fields
	if !deskDecode(raw, &o) || !o.exact("id", "name") {
		return false
	}
	id, ok := deskString(o["id"])
	return ok && assetID.MatchString(id) && deskBoundedString(o["name"], 60)
}

func validQuote(raw json.RawMessage) bool {
	var o fields
	if !deskDecode(raw, &o) || !o.exact("id", "text", "by") {
		return false
	}
	id, ok := deskString(o["id"])
	text, _ := deskString(o["text"])
	return ok && eventID.MatchString(id) && strings.TrimSpace(text) != "" &&
		deskBoundedString(o["text"], 160) && deskBoundedString(o["by"], 60)
}

func listed(raw json.RawMessage, limit int, valid func(json.RawMessage) bool) bool {
	var rows []json.RawMessage
	if !deskDecode(raw, &rows) || len(rows) > limit {
		return false
	}
	seen := map[string]bool{}
	for _, row := range rows {
		if !valid(row) {
			return false
		}
		id := rowID(row)
		if seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

func rowID(raw json.RawMessage) string {
	var o fields
	deskDecode(raw, &o)
	id, _ := deskString(o["id"])
	return id
}

func validLooks(m map[string]json.RawMessage) bool {
	if r, ok := m["view"]; ok && !deskView(r) {
		return false
	}
	if r, ok := m["wallpaper"]; ok {
		id, text := deskString(r)
		if !text || (id != "" && !assetID.MatchString(id) && !builtinID.MatchString(id)) {
			return false
		}
	}
	if r, ok := m["quotePick"]; ok {
		id, text := deskString(r)
		if !text || (id != "" && !quoteID.MatchString(id)) {
			return false
		}
	}
	if r, ok := m["wallpapers"]; ok && !listed(r, maxWallpapers, validWallpaper) {
		return false
	}
	if r, ok := m["myQuotes"]; ok && !listed(r, maxQuotes, validQuote) {
		return false
	}
	return true
}

// Adding is idempotent for an identical row. Removing names the row, so a sync
// that reordered the list cannot remove a neighbour.
func (s fields) editRow(op fields, key string, add bool) bool {
	rows := []json.RawMessage{}
	if s[key] != nil && !deskDecode(s[key], &rows) {
		return false
	}
	name, _ := deskString(op["name"])
	if add {
		if !op.exact("kind", "value") {
			return false
		}
		name = rowID(op["value"])
	} else if !op.exact("kind", "name") {
		return false
	}
	at := -1
	for i, row := range rows {
		if rowID(row) == name {
			at = i
		}
	}
	switch {
	case add && at >= 0:
		return string(canonicalState(rows[at])) == string(canonicalState(op["value"]))
	case add:
		rows = append(rows, op["value"])
	case at < 0:
		return false
	default:
		rows = append(rows[:at], rows[at+1:]...)
	}
	s[key] = encoded(rows)
	return true
}
