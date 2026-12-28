package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
)

const featuresHeader = "X-Pixel-Features"

// A bare name is an optional field. A dotted name extends an existing
// choice. The timer header predates this list and remains independent.
var deskFeatures = []string{"captures", "pins", "cardSources", "step0", "step1", "step2", "step3", "restartDay", "nowIndex", "keepGoing", "view.now", "theme.shelf", "theme.type", "theme.blueprint", "theme.botanical", "theme.month", "slot", "dial", "digits", "hide", "pet.fox", "pet.bear", "pet.penguin", "pet.frog"}

// announced is what this build tells the other device it understands.
var announced = strings.Join(append(slices.Clone(deskFeatures), agendaMore), ",")

// The first entry is the default when there is no agreed choice yet.
var baseChoices = map[string][]string{
	"view":  {"desk", "simple", "clock", "analogue", "wallpaper", "photo"},
	"theme": {"pixel", "quiet", "press", "clean", "auto"},
	"pet":   {"cat", "rabbit", "owl"},
}

func deskChoice(key string, raw json.RawMessage) bool {
	value, ok := deskString(raw)
	return ok && (slices.Contains(baseChoices[key], value) || slices.Contains(deskFeatures, key+"."+value))
}

var stepKeys = [4]string{"step0", "step1", "step2", "step3"}

func validNow(s fields) bool {
	if raw := s["restartDay"]; raw != nil {
		date, _ := deskString(raw)
		day, _ := deskString(s["day"])
		if !deskDate(date) || date > day {
			return false
		}
	}
	if raw := s["nowIndex"]; raw != nil {
		var i int
		if !deskDecode(raw, &i) || i < 0 || i >= len(stepKeys) {
			return false
		}
	}
	if raw := s["keepGoing"]; raw != nil && (string(raw) != "true" || integer(s["duration"]) != 5 || integer(s["end"]) != 0 || integer(s["left"]) != 0 || string(s["rest"]) == "true" || s["follow"] != nil) {
		return false
	}
	for _, key := range stepKeys {
		if raw := s[key]; raw != nil {
			var row fields
			if !deskDecode(raw, &row) || !row.exact("task", "text") || !deskBoundedString(row["task"], 56) || deskEnum(row["task"], "") || !deskBoundedString(row["text"], 80) {
				return false
			}
		}
	}
	return true
}

func (s fields) setNext(op fields) bool {
	var i int
	if !op.exact("kind", "index", "day", "task", "value") || !same(op["day"], s["day"]) || !deskDecode(op["index"], &i) || i < 0 || i >= len(stepKeys) {
		return false
	}
	tasks, _ := tasksOf(s)
	if strings.TrimSpace(tasks[i]) == "" || !deskEnum(op["task"], tasks[i]) {
		return false
	}
	s[stepKeys[i]] = encoded(fields{"task": op["task"], "text": op["value"]})
	return true
}

const maxHidden = 80

// mergeHidden joins what each device hid or showed while they were apart.
func (m *merger) mergeHidden(out fields) {
	if m.a["hide"] == nil || m.b["hide"] == nil {
		if m.a["hide"] != nil {
			out["hide"] = m.a["hide"]
		} else if m.b["hide"] != nil {
			out["hide"] = m.b["hide"]
		}
		return
	}
	marks := func(s fields) []string {
		list, _ := deskString(s["hide"])
		return strings.Fields(list)
	}
	newer, older := m.order("hide")
	base, x, y := marks(m.base), marks(newer), marks(older)
	list := []string{}
	for _, mark := range append(slices.Clone(y), x...) {
		if !slices.Contains(list, mark) && (slices.Contains(x, mark) && slices.Contains(y, mark) || !slices.Contains(base, mark)) {
			list = append(list, mark)
		}
	}
	// The oldest event gives way first, then the oldest calendar.
	for len(list) > maxHidden {
		i := max(0, slices.IndexFunc(list[:len(list)-1], func(mark string) bool { return mark[0] == 'e' }))
		list = slices.Delete(list, i, i+1)
	}
	out["hide"] = encoded(strings.Join(list, " "))
}

func (m *merger) mergeNow(out fields) {
	if m.a["captures"] != nil || m.b["captures"] != nil {
		m.captures(out)
		m.closeThoughts(out)
	}
	x, _ := deskString(m.a["restartDay"])
	y, _ := deskString(m.b["restartDay"])
	if day := max(x, y); day != "" {
		out["restartDay"] = encoded(day)
	}

	m.mergeHidden(out)

	// A cleared step has empty text. Absence means an older copy never
	// saw the field, even if it was upgraded before reconnecting.
	for _, key := range append(stepKeys[:], "nowIndex") {
		if m.a[key] != nil && m.b[key] == nil {
			out[key] = m.a[key]
		}
		if m.b[key] != nil && m.a[key] == nil {
			out[key] = m.b[key]
		}
	}

	tasks, _ := tasksOf(out)
	// A new day can put one task in different places. Its step goes along.
	defer func() {
		for i, key := range stepKeys {
			if tasks[i] == "" {
				continue
			}
			newer, older := m.order(key)
			x, y, was := stepFor(newer, tasks[i]), stepFor(older, tasks[i]), stepOf(stepFor(m.base, tasks[i])).Text
			if stepOf(out[key]).Task != tasks[i] {
				if x == nil || (y != nil && stepOf(x).Text == was) {
					x, y = y, x
				}
				if x != nil {
					out[key] = x
				}
			}
			for _, raw := range []json.RawMessage{x, y} {
				lost := leftover{Kind: "step", Text: stepOf(raw).Text}
				if lost.Text != "" && lost.Text != was && lost.Text != stepOf(out[key]).Text && !slices.Contains(m.left, lost) {
					m.left = append(m.left, lost)
				}
			}
		}
	}()
	// Steps have their own edit times. Prefer one for the winning priority.
	for i, key := range stepKeys {
		newer, older := m.order(key)
		a, b := newer[key], older[key]
		if a == nil || b == nil || same(a, b) {
			continue
		}
		var x, y struct{ Task, Text string }
		deskDecode(a, &x)
		deskDecode(b, &y)
		if y.Task == tasks[i] && x.Task != tasks[i] {
			out[key] = b
		}
		if same(out[key], b) {
			b, x, y = a, y, x
		}
		if !same(b, m.base[key]) && y.Text != "" && y.Text != x.Text {
			m.left = append(m.left, leftover{Kind: "step", Text: y.Text})
		}
	}
}

// stepFor is the next step a side keeps with a task, wherever the task stands.
func stepFor(side fields, task string) json.RawMessage {
	names, _ := tasksOf(side)
	if at := slices.Index(names, task); at >= 0 && stepOf(side[stepKeys[at]]).Task == task {
		return side[stepKeys[at]]
	}
	return nil
}

// closeThoughts marks thoughts done whose priority is finished or back.
func (m *merger) closeThoughts(out fields) {
	var rows []capture
	deskDecode(out["captures"], &rows)
	changed := false
	for i := range rows {
		if !rows[i].Done && slices.Contains(m.over, rows[i].ID) {
			rows[i].Done, changed = true, true
		}
	}
	if changed {
		out["captures"] = encoded(rows)
	}
}

// Remember the last ordinary choice even while both copies use a newer
// one. A peer may go back to an earlier build after the next disconnect.
func (l syncLink) rememberChoices(state json.RawMessage) fields {
	var m fields
	deskDecode(state, &m)
	choices := fields{}
	for key, values := range baseChoices {
		if deskEnum(m[key], values...) {
			choices[key] = m[key]
			continue
		}
		if l.Last[key] != nil {
			choices[key] = l.Last[key]
		}
		// A choice that only some versions know is kept beside it.
		if m[key] != nil {
			choices[key+".more"] = m[key]
		}
	}
	return choices
}

// Older links kept only ordinary choices. Fill gaps from an agreed desk
// without replacing a choice already remembered on a newer link.
func (l *syncLink) recoverChoices(agreed json.RawMessage) bool {
	if l.Last == nil {
		l.Last = l.rememberChoices(agreed)
		return true
	}
	changed := false
	for key, value := range l.rememberChoices(agreed) {
		if strings.HasSuffix(key, ".more") && l.Last[key] == nil {
			l.Last[key] = value
			changed = true
		}
	}
	return changed
}

// agreedDesk undoes newer choices made here while apart. If putting ordinary
// ones back gives the agreed ID, the rebuilt desk is the one both sides had.
// Otherwise the desk comes back as it is.
func (l syncLink) agreedDesk(state json.RawMessage) json.RawMessage {
	var own fields
	if !deskDecode(state, &own) {
		return state
	}
	var newer []string
	for key, values := range baseChoices {
		if l.Last[key] != nil && !deskEnum(own[key], values...) {
			newer = append(newer, key)
		}
	}
	// Try every combination. There are at most three such choices.
	for undo := range 1 << len(newer) {
		m := maps.Clone(own)
		for i, key := range newer {
			if undo&(1<<i) != 0 {
				m[key] = l.Last[key]
			}
		}
		if d := shared(encoded(m)); d.ID == l.Base || withoutCaptures(d).ID == l.Base {
			return d.State
		}
	}
	return state
}

func hasExtensions(state json.RawMessage) bool {
	var m fields
	deskDecode(state, &m)
	for _, feature := range deskFeatures {
		key, value, choice := strings.Cut(feature, ".")
		if m[key] != nil && (!choice || deskEnum(m[key], value)) {
			return true
		}
	}
	return false
}

func (h *withheld) limit(header string, known fields) {
	peer := strings.Split(header, ",")
	for i := range peer {
		peer[i] = strings.TrimSpace(peer[i])
	}
	for _, feature := range deskFeatures {
		if slices.Contains(peer, feature) {
			continue
		}
		key, value, choice := strings.Cut(feature, ".")
		if !choice {
			h.omit = append(h.omit, key)
			continue
		}
		fallback := known[key]
		if last, _ := deskString(known[key+".more"]); last != "" && slices.Contains(peer, key+"."+last) {
			fallback = known[key+".more"]
		} else if !deskEnum(fallback, baseChoices[key]...) {
			fallback = encoded(baseChoices[key][0])
		}
		h.choices = append(h.choices, heldChoice{key, value, fallback})
	}
}

type heldChoice struct {
	key, value string
	fallback   json.RawMessage
}

func (h withheld) project(m fields) {
	for _, key := range h.omit {
		delete(m, key)
	}
	for _, c := range h.choices {
		if deskEnum(m[c.key], c.value) {
			m[c.key] = c.fallback
		}
	}
}

// Project a copy. The local times must survive an upgrade or a retry.
func (h withheld) wireEdits(state json.RawMessage, e edits) edits {
	if !h.held() {
		return e
	}
	wire := e.copied()
	if h.hideAwake {
		delete(wire.Ms, "awake")
	}
	for _, key := range h.omit {
		delete(wire.Ms, key)
	}
	if h.on {
		delete(wire.Ms, "followed")
		delete(wire.Ms, "follow")
	}
	if len(h.choices) > 0 {
		var own fields
		deskDecode(state, &own)
		for _, c := range h.choices {
			if deskEnum(own[c.key], c.value) {
				delete(wire.Ms, c.key)
			}
		}
	}
	return wire
}

func (h withheld) restoreFields(a, m fields, mine, after edits) {
	for _, key := range h.omit {
		if a[key] == nil {
			continue
		}
		if key == "keepGoing" {
			before := timerPart(encoded(a))
			delete(before, key)
			if same(encoded(before), timerOf(m)) {
				m[key] = a[key]
			}
			continue
		}
		if key == "cardSources" {
			inheritCardSources(a, m)
		} else {
			m[key] = a[key]
		}
		after.Ms[key] = mine.at(key)
	}
	for _, c := range h.choices {
		if deskEnum(a[c.key], c.value) {
			m[c.key] = a[c.key]
			after.Ms[c.key] = mine.at(c.key)
		}
	}
}
