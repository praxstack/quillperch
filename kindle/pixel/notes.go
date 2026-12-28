package main

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"time"
)

const noteLimit = 1500

func cmdNoteShow(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 1, "note show [date]"); err != nil {
		return nil, err
	}
	// Check the date first, then read it again on the app's clock.
	if _, err := dayOf(strings.Join(pos, ""), x.now()); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	day, _ := dayOf(strings.Join(pos, ""), d.at(x.now()))
	line := d.Journal[day]
	if line == "" && day <= d.Archived {
		old, err := x.archivedYear(day[:4])
		if err != nil && !errors.Is(err, errNoYear) {
			return nil, err
		}
		line = old.Journal[day]
	}
	data := map[string]any{"date": day, "note": line}
	if line == "" {
		line = "No note for " + day + "."
	}
	return saved(d.Revision, line, data), nil
}

func cmdNoteSet(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 1, -1, "note set <text|-> [--date <date>] [--append]"); err != nil {
		return nil, err
	}
	day, err := dayOf(opt["date"], x.now())
	if err != nil {
		return nil, err
	}
	words := strings.Join(pos, " ")
	if words == "-" && !x.agent {
		data, err := io.ReadAll(io.LimitReader(x.in, 64<<10))
		if err != nil {
			return nil, usage("Could not read the note from stdin.")
		}
		words = string(data)
	}
	if words, err = text("note", words, noteLimit, true); err != nil {
		return nil, err
	}
	_, add := opt["append"]
	rev, err := x.change(func(d *desk, now time.Time) ([]op, bool, error) {
		note := words
		day, _ = dayOf(opt["date"], now)
		old := d.Journal[day]
		if add && old == "" && day <= d.Archived {
			year, err := x.archivedYear(day[:4])
			if err != nil && !errors.Is(err, errNoYear) {
				return nil, false, err
			}
			old = year.Journal[day]
		}
		if add && old != "" {
			var err error
			if note, err = text("note with your addition", old+"\n"+words, noteLimit, true); err != nil {
				return nil, false, err
			}
		}
		return []op{{"kind": "SaveNote", "name": day, "value": note}}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Saved the note for "+day+".", map[string]any{"date": day}), nil
}

func cmdCardList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "card list"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	cards, b := []map[string]string{}, strings.Builder{}
	for i, c := range d.Extra {
		// A removed card keeps its place and is due at the end of time.
		if len(c) == 3 && d.Reviews[strconv.Itoa(7+i)].Due != 253402300799999 {
			cards = append(cards, map[string]string{"subject": c[0], "question": c[1], "answer": c[2]})
			b.WriteString(oneLine(c[0]) + ": " + oneLine(c[1]) + "\n      " + indent(c[2]) + "\n")
		}
	}
	if len(cards) == 0 {
		b.WriteString("No cards of your own yet.")
	}
	return saved(d.Revision, b.String(), map[string]any{"cards": cards}), nil
}

func cmdCardAdd(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 3, 3, "card add <subject> <question> <answer>, with each part in quotes"); err != nil {
		return nil, err
	}
	card := []string{"", "", ""}
	for i, part := range []struct {
		name  string
		limit int
	}{{"subject", 60}, {"question", 180}, {"answer", 500}} {
		var err error
		if card[i], err = text(part.name, pos[i], part.limit, i > 0); err != nil {
			return nil, err
		}
	}
	rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
		return []op{{"kind": "AddCard", "index": len(d.Extra), "value": card}}, false, nil
	})
	if err != nil {
		return nil, err
	}
	return saved(rev, "Added the card.", nil), nil
}
