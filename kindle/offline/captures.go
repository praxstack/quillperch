package main

import (
	"encoding/json"
	"slices"
	"strings"
)

const maxCaptures = 100

type capture struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	At   int64  `json:"at"`
	Done bool   `json:"done"`
}

func validCapture(raw json.RawMessage) bool {
	var row fields
	var done bool
	var at int64
	if !deskDecode(raw, &row) || !row.exact("id", "text", "at", "done") {
		return false
	}
	text, _ := deskString(row["text"])
	return eventID.MatchString(rowID(raw)) && strings.TrimSpace(text) != "" && deskUTF16Len(text) <= 280 &&
		!strings.ContainsAny(text, "\r\n\x00") &&
		deskDecode(row["at"], &at) && at > 0 && at < 253402300800000 && deskDecode(row["done"], &done)
}

func (row capture) older(other capture) bool {
	return row.At < other.At || row.At == other.At && row.ID < other.ID
}

func oldestDone(rows []capture) int {
	oldest := -1
	for i, row := range rows {
		if row.Done && (oldest < 0 || row.older(rows[oldest])) {
			oldest = i
		}
	}
	return oldest
}

func (s fields) editCapture(op fields, add bool) bool {
	var rows []capture
	deskDecode(s["captures"], &rows)
	var item capture
	if add {
		if !op.exact("kind", "value") || !validCapture(op["value"]) || !deskDecode(op["value"], &item) || item.Done {
			return false
		}
	} else if !op.exact("kind", "name") || !deskDecode(op["name"], &item.ID) {
		return false
	}
	for i, row := range rows {
		if row.ID == item.ID {
			if add {
				return row == item
			}
			rows[i].Done = true
			s["captures"] = encoded(rows)
			return true
		}
	}
	if !add {
		return false
	}
	if len(rows) == maxCaptures {
		resolved := oldestDone(rows)
		if resolved < 0 {
			return false
		}
		rows = slices.Delete(rows, resolved, resolved+1)
	}
	s["captures"] = encoded(append(rows, item))
	return true
}

func (row capture) replacementID() string {
	return fingerprint(encoded([]string{row.ID, row.Text}))[:32]
}

// A lost reply can leave the reader using an ID the Mac already reassigned.
// Match both the replacement ID and its words before replaying a later edit.
func retryCaptures(reader, sent json.RawMessage) json.RawMessage {
	var incoming, reply fields
	var rows, assigned []capture
	if !deskDecode(reader, &incoming) || !deskDecode(incoming["captures"], &rows) ||
		!deskDecode(sent, &reply) || !deskDecode(reply["captures"], &assigned) {
		return reader
	}
	words := map[string]string{}
	for _, row := range assigned {
		words[row.ID] = row.Text
	}
	changed := false
	for i, row := range rows {
		if text, ok := words[row.ID]; ok && text != row.Text {
			if id := row.replacementID(); words[id] == row.Text {
				rows[i].ID = id
				changed = true
			}
		}
	}
	if !changed {
		return reader
	}
	incoming["captures"] = encoded(rows)
	return encoded(incoming)
}

func (m *merger) captures(out fields) {
	newer, older := m.order("captures")
	a, b := newer["captures"], older["captures"]
	if m.parked {
		// Both sides had no list yesterday, so none today is an empty one.
		if a == nil {
			a = json.RawMessage("[]")
		}
		if b == nil {
			b = json.RawMessage("[]")
		}
	}
	// Absence on an earlier copy is not a deletion.
	if b == nil {
		out["captures"] = a
		return
	}
	if a == nil {
		out["captures"] = b
		return
	}
	var first, second, base []capture
	deskDecode(a, &first)
	deskDecode(b, &second)
	deskDecode(m.base["captures"], &base)
	agreed := map[string]string{}
	for _, row := range base {
		agreed[row.ID] = row.Text
	}
	seen := map[string]int{}
	rows := make([]capture, 0, len(first)+len(second))
	known := map[string]int{}
	var published []capture
	collision := false
	for _, row := range append(first, second...) {
		if agreed[row.ID] == row.Text {
			seen[row.ID]++
		}
		for {
			i, found := known[row.ID]
			if !found {
				known[row.ID] = len(rows)
				rows = append(rows, row)
				break
			}
			if rows[i].Text == row.Text {
				rows[i].Done = rows[i].Done || row.Done
				break
			}
			if !collision {
				deskDecode(m.mac["captures"], &published)
				collision = true
			}
			// The Mac may have written this ID to the inbox before the
			// first sync. Keep that association unless both desks agreed.
			original := agreed[row.ID]
			if original == "" {
				for _, local := range published {
					if local.ID == row.ID {
						original = local.Text
						break
					}
				}
			}
			if original == row.Text || (original != rows[i].Text && rows[i].Text > row.Text) {
				rows[i], row = row, rows[i]
			}
			row.ID = row.replacementID()
		}
	}
	// With only one changed list, honour its evictions. A reused ID is
	// never an edit to the original words.
	if !collision {
		var changed []capture
		if same(a, m.base["captures"]) {
			changed = second
		} else if same(b, m.base["captures"]) {
			changed = first
		}
		if changed != nil {
			for i, row := range changed {
				changed[i].Done = rows[known[row.ID]].Done
			}
			out["captures"] = encoded(changed)
			return
		}
	}
	// Only a completed row can have been trimmed from the other list.
	for id, count := range seen {
		if count == 1 {
			rows[known[id]].Done = true
		}
	}
	for len(rows) > maxCaptures {
		i := oldestDone(rows)
		if i < 0 {
			m.capturesFull = true
			out["captures"] = m.a["captures"]
			return
		}
		rows = slices.Delete(rows, i, i+1)
	}
	out["captures"] = encoded(rows)
}

func (a *app) setCapturesFull(full bool) {
	if a.capturesFull.Swap(full) != full {
		a.announce()
	}
}

func withoutCaptures(d deskCopy) deskCopy {
	return shared(withheld{omit: []string{"captures"}}.outgoing(d.State))
}
