package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const blockStart = "<!-- pixel:start -->"
const blockEnd = "<!-- pixel:end -->"

var errBlock = errors.New("Check the two Pixel markers and the text inside them. The daily note is unchanged.")

// Keep the last exported priorities, and just a digest of the part that
// comes from the desk. Never silently replace an edit to that part.
type dailyBase struct {
	Day   string
	Tasks []string
	Done  []bool
	Body  string
}

type dailyExport struct {
	Base        dailyBase
	Digest      string
	BlockDigest string `json:",omitempty"`
	BeforeID    string `json:",omitempty"`
}

var dailyMarker = regexp.MustCompile(`(?i)<!--\s*pixel\s*:\s*(start|end)\b`)

func splitDaily(text string) (prefix, block, suffix string, err error) {
	prefix, rest, start := strings.Cut(text, blockStart)
	block, suffix, end := strings.Cut(rest, blockEnd)
	markers := dailyMarker.FindAllStringIndex(text, 3)
	if !start && len(markers) == 0 {
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		return text, "", "", nil
	}
	if !start || !end || block == "" || len(markers) != 2 || strings.Count(text, "pixel:start") != 1 || strings.Count(text, "pixel:end") != 1 {
		return "", "", "", errBlock
	}
	return prefix, block, suffix, nil
}

func dailyBody(s fields, day string) string {
	var history map[string]int
	var journal map[string]string
	var plan struct{ Tasks []string }
	deskDecode(s["history"], &history)
	deskDecode(s["journal"], &journal)
	deskDecode(s["tomorrow"], &plan)
	body := fmt.Sprintf("\nFocus: %d min\n\nReflection\n%s\n\nTomorrow\n", history[day], strings.ReplaceAll(journal[day], "\r\n", "\n"))
	for _, task := range plan.Tasks {
		if task != "" {
			body += "- " + task + "\n"
		}
	}
	return body
}

func dailyText(s fields, day string) (string, dailyBase, error) {
	tasks, done := tasksOf(s)
	text := "\n" + day + "\n"
	for i, task := range tasks {
		if strings.ContainsAny(task, "\r\n") {
			return "", dailyBase{}, errBlock
		}
		tick := " "
		if done[i] {
			tick = "x"
		}
		text += "- [" + tick + "] " + task + "\n"
	}
	body := dailyBody(s, day)
	text += body
	if dailyMarker.MatchString(text) || strings.Contains(text, "pixel:start") || strings.Contains(text, "pixel:end") {
		return "", dailyBase{}, errBlock
	}
	return text, dailyBase{day, tasks, done, fingerprint([]byte(body))}, nil
}

func (b dailyBase) validFor(day string) bool {
	return b.Day == day && len(b.Tasks) == 4 && len(b.Done) == 4
}

func (a *app) importDaily(s fields, day, block, fileID string, link *noteLink) ([]fields, error) {
	if block == "" {
		return nil, nil
	}
	lines := strings.SplitN(strings.ReplaceAll(block, "\r\n", "\n"), "\n", 7)
	if len(lines) != 7 || lines[0] != "" || !deskDate(lines[1]) {
		return nil, errBlock
	}
	if lines[1] != day {
		return nil, errors.New("This Pixel block is for another day. The daily note is unchanged.")
	}
	// A person may have edited just one line after an interrupted write.
	// The other lines can still belong to either export.
	base, pending := link.Base, link.Base
	mayHaveLanded := false
	if p := link.Pending; p != nil && p.Base.validFor(day) {
		pending = p.Base
		mayHaveLanded = p.BeforeID == "" || p.BeforeID != fileID
	}
	known := base.validFor(day)
	tasks, done := tasksOf(s)
	var ops []fields
	var displaced []leftover
	if body := lines[6]; body != dailyBody(s, day) {
		if digest := fingerprint([]byte(body)); known && digest != base.Body && digest != pending.Body {
			return nil, errBlock
		}
		if !known {
			// A full reflection plus the plan can exceed one kept note.
			start, units := 0, 0
			for i, r := range body {
				n := deskUTF16Len(string(r))
				if units+n > maxNote {
					displaced = append(displaced, leftover{Kind: "note", Day: day, Text: body[start:i]})
					start, units = i, 0
				}
				units += n
			}
			if start < len(body) {
				displaced = append(displaced, leftover{Kind: "note", Day: day, Text: body[start:]})
			}
		}
	}
	for i, line := range lines[2:6] {
		if len(line) < 5 || line[:3] != "- [" || line[4] != ']' || !strings.ContainsRune(" xX", rune(line[3])) || len(line) > 5 && line[5] != ' ' {
			return nil, errBlock
		}
		task := strings.TrimPrefix(line[5:], " ")
		if deskUTF16Len(task) > 56 {
			return nil, errBlock
		}
		tick := line[3] != ' '
		if !known {
			if task != "" && task != tasks[i] {
				displaced = append(displaced, leftover{Kind: "priority", Day: day, Text: task})
			}
			continue
		}
		// The old row can also be a person's undo after the swap.
		if mayHaveLanded && task != "" && task == base.Tasks[i] && tick == base.Done[i] &&
			(task != pending.Tasks[i] || tick != pending.Done[i]) && (task != tasks[i] || tick != done[i]) {
			displaced = append(displaced, leftover{Kind: "priority", Day: day, Text: task})
		}
		// Compare the tick with the export that supplied its text.
		row := base
		if task == pending.Tasks[i] && (task != base.Tasks[i] || tick == pending.Done[i]) {
			row = pending
		}
		importText := task != row.Tasks[i] && task != tasks[i]
		if importText {
			if tasks[i] != "" && (tasks[i] != base.Tasks[i] || tasks[i] != pending.Tasks[i]) {
				displaced = append(displaced, leftover{Kind: "priority", Day: day, Text: tasks[i]})
			}
			ops = append(ops, fields{"kind": encoded("SetPriority"), "day": encoded(day), "index": encoded(i), "value": encoded(task)})
		}
		if tick != done[i] && tick != row.Done[i] && (tasks[i] == row.Tasks[i] || task == tasks[i] || importText) {
			ops = append(ops, fields{"kind": encoded("SetDone"), "day": encoded(day), "index": encoded(i), "value": encoded(tick)})
		}
	}
	for _, item := range displaced {
		if err := a.noteKept(string(encoded(item))); err != nil {
			return nil, err
		}
	}
	return ops, nil
}

func (a *app) daily(v noteFiles, path, day string, link *noteLink, save func() error) error {
	for attempt := 0; attempt < 4; attempt++ {
		file, err := v.read(path, noteSize)
		if err != nil {
			return err
		}
		if link.IntoDaily && !file.exists {
			return nil
		}
		prefix, block, suffix, err := splitDaily(file.text)
		if err != nil {
			return err
		}
		r, err := a.current()
		if err != nil {
			return err
		}
		var s fields
		deskDecode(r.State, &s)
		shown, _ := deskString(s["day"])
		if today := deskToday(); early(s) || string(s["clockHold"]) == "true" {
			return errors.New("Open the desk to check today's date.")
		} else if day != today || shown != day {
			// Only a page turns the day, and the window can be closed at
			// midnight. The next pass after that writes today's note.
			return nil
		}
		// The file may have landed before the last pass could confirm it.
		if p := link.Pending; p != nil && p.Base.Day == day {
			match := p.BlockDigest == fingerprint([]byte(block))
			if p.BlockDigest == "" {
				match = p.Digest == fingerprint([]byte(file.text))
			}
			if match {
				link.Base, link.DailyWrite, link.Pending = p.Base, p.Digest, nil
			}
		}
		ops, err := a.importDaily(s, day, block, file.id, link)
		if err != nil {
			return err
		}
		if len(ops) > 0 {
			if _, err = a.applyTo(r.Revision, ops); err != nil && err != errMoved {
				return err
			}
			continue
		}
		next, b, err := dailyText(s, day)
		if err != nil {
			return err
		}
		if block != next {
			text := prefix + blockStart + next + blockEnd + suffix
			link.Pending = &dailyExport{Base: b, Digest: fingerprint([]byte(text)), BlockDigest: fingerprint([]byte(next)), BeforeID: file.id}
			if err := save(); err != nil {
				return err
			}
			err = v.replace(file, text)
			if err == errAgain {
				continue
			}
			if err != nil {
				return err
			}
		}
		link.Base, link.Pending = b, nil
		return nil
	}
	return errAgain
}

func (a *app) deliverCaptures(v noteFiles, path string) error {
	r, err := a.current()
	if err != nil {
		return err
	}
	var s fields
	deskDecode(r.State, &s)
	var rows []capture
	deskDecode(s["captures"], &rows)
	if len(rows) == 0 {
		return nil
	}
	ledger := filepath.Join(a.dir, "delivered.json")
	delivered := map[string]bool{}
	raw, err := readBounded(ledger, noteSize)
	if !os.IsNotExist(err) && (err != nil || !deskDecode(raw, &delivered)) {
		return errSave
	}
	var pending []capture
	var ticks []fields
	for _, row := range rows {
		if !delivered[row.ID] {
			pending = append(pending, row)
		}
		if !row.Done {
			ticks = append(ticks, fields{"kind": encoded("DoneCapture"), "name": encoded(row.ID)})
		}
	}
	if len(pending) > 0 {
		sort.Slice(pending, func(i, j int) bool { return pending[i].older(pending[j]) })
		if err := writeInbox(v, path, pending); err != nil {
			return err
		}
		// Record delivery only after the complete inbox is durable. On a crash
		// before this save, the next pass checks the markers in the file again.
		for _, row := range pending {
			delivered[row.ID] = true
		}
		data := encoded(delivered)
		if len(data) > noteSize || replaceFile(ledger, data) != nil {
			return errSave
		}
	}
	rev := r.Revision
	for len(ticks) > 0 {
		n := min(64, len(ticks))
		rev, err = a.applyTo(rev, ticks[:n])
		if err != nil {
			return err
		}
		ticks = ticks[n:]
	}
	return nil
}

func writeInbox(v noteFiles, path string, pending []capture) error {
	for attempt := 0; attempt < 4; attempt++ {
		file, err := v.read(path, noteSize)
		if err != nil {
			return err
		}
		var add strings.Builder
		for _, row := range pending {
			marker := "<!-- pixel:capture:" + row.ID + " -->"
			if strings.Contains(file.text, marker) {
				continue
			}
			if add.Len() == 0 && file.text != "" && !strings.HasSuffix(file.text, "\n") {
				add.WriteByte('\n')
			}
			fmt.Fprintf(&add, "- [ ] %s (captured %s)\n%s\n", row.Text, time.UnixMilli(row.At).In(deskZone()).Format("15:04"), marker)
		}
		if add.Len() != 0 {
			err = v.replace(file, file.text+add.String())
			if err == errAgain {
				continue
			}
			if err != nil {
				return err
			}
		}
		return nil
	}
	return errAgain
}
