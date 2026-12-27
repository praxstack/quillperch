package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strings"
	"time"
)

// agendaKey names a calendar in the desk's copy. It matches Agenda.key in
// mac/Agenda.swift. pixel calendar list prints the identifier it is made from.
func agendaKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:16])
}

// deskMark matches the page's own marks. The desk stores no name or title.
func deskMark(kind, text string) string {
	h := fnv.New32a()
	h.Write([]byte(text))
	return fmt.Sprintf("%s%08x", kind, h.Sum32())
}

// cmdHide leaves a calendar or event off the home page, or brings it back.
func cmdHide(hide bool) func(*tool, []string, map[string]string) (*answer, error) {
	name := "show"
	if hide {
		name = "hide"
	}
	return func(x *tool, pos []string, _ map[string]string) (*answer, error) {
		if err := count(pos, 1, 1, "calendar "+name+" <calendar or title>"); err != nil {
			return nil, err
		}
		want, err := text("calendar", pos[0], 512, false)
		if err != nil {
			return nil, err
		}
		var feed struct {
			Calendars []struct{ ID, Name, Account string }
			Events    []agendaEvent
		}
		data, code, err := x.client.send("GET", "/agenda", nil, 10*time.Second)
		if err != nil {
			return nil, err
		}
		if code != 204 && json.Unmarshal(data, &feed) != nil {
			return nil, internal("The calendar copy cannot be read.")
		}
		label := ""
		rev, err := x.change(func(d *desk, _ time.Time) ([]op, bool, error) {
			marks, called := []string{}, []string{}
			add := func(mark, name string) {
				if !slices.Contains(marks, mark) {
					marks, called = append(marks, mark), append(called, name)
				}
			}
			if strings.EqualFold(want, "desk") {
				add(deskMark("c", "desk"), "events added on this desk")
			}
			for _, c := range feed.Calendars {
				if c.ID == want || c.ID == agendaKey(want) || strings.EqualFold(c.Name, want) || strings.EqualFold(c.Account+"/"+c.Name, want) {
					add(deskMark("c", c.ID), c.Name)
				}
			}
			if len(marks) == 0 {
				for _, e := range feed.Events {
					if strings.EqualFold(e.Title, want) {
						add(deskMark("e", e.Calendar+"\n"+e.Title), e.Title)
					}
				}
				for _, e := range d.Events {
					if strings.EqualFold(e.Title, want) {
						add(deskMark("e", "desk\n"+e.Title), e.Title)
					}
				}
			} else if len(marks) > 1 {
				return nil, false, refused("More than one calendar matches, so use account/name.", "")
			}
			if len(marks) == 0 {
				return nil, false, refused("No shared calendar or coming event has that name.", "pixel calendar list shows the calendars.")
			}
			label = called[0]
			list := strings.Fields(d.Hide)
			list = slices.DeleteFunc(list, func(m string) bool { return slices.Contains(marks, m) })
			if hide {
				list = append(list, marks...)
				for len(list) > 80 {
					i := max(0, slices.IndexFunc(list[:len(list)-1], func(m string) bool { return m[0] == 'e' }))
					list = slices.Delete(list, i, i+1)
				}
			}
			return []op{setting("hide", strings.Join(list, " "))}, false, nil
		})
		if err != nil {
			return nil, err
		}
		word := "Shown on the desk: "
		if hide {
			word = "Left off the desk: "
		}
		return saved(rev, word+oneLine(label), map[string]any{"name": label, "hidden": hide}), nil
	}
}
