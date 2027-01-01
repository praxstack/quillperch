package main

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

func cmdVersion(x *tool, pos []string, _ map[string]string) (*answer, error) {
	return &answer{map[string]any{"version": version}, "pixel " + version}, count(pos, 0, 0, "version")
}

func cmdStatus(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "status"); err != nil {
		return nil, err
	}
	var s status
	if err := x.client.json("GET", "/status", nil, 10*time.Second, &s); err != nil {
		return nil, err
	}
	line := "Kindle sync: " + s.Peer.State
	if s.Peer.LastSync > 0 {
		line += ", last sync " + time.Unix(s.Peer.LastSync, 0).In(x.now().Location()).Format("2006-01-02 15:04")
	}
	if len(s.Peer.Held) > 0 {
		line += "\nNot shared: " + strings.Join(s.Peer.Held, ", ") + ". Update Quillperch on the Kindle."
	}
	data := map[string]any{"version": s.Version, "peer": s.Peer}
	if s.NotesProblem != "" {
		line += "\n" + s.NotesProblem
		data["notesProblem"] = s.NotesProblem
	}
	return saved(s.Revision, fmt.Sprintf("Quillperch %s is running.\nRevision %d\n%s", s.Version, s.Revision, line), data), nil
}

func cmdOpen(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "open"); err != nil {
		return nil, err
	}
	if x.launch() != nil {
		if !mac {
			return nil, noHelper()
		}
		return nil, &problem{exitDown, "not_installed", "macOS could not open Quillperch.", "Move the app to Applications, open it once, then try again."}
	}
	var s status
	var err error
	for stop := time.Now().Add(20 * time.Second); time.Now().Before(stop); {
		if err = x.client.json("GET", "/status", nil, 3*time.Second, &s); err == nil {
			if !mac && !x.quiet {
				return x.page()
			}
			return saved(s.Revision, "Quillperch is open.", nil), nil
		}
		var p *problem
		if errors.As(err, &p) && p.Exit != exitDown {
			return nil, err
		}
		time.Sleep(250 * time.Millisecond)
	}
	if !mac {
		return nil, &problem{exitDown, "not_ready", "The desk helper did not answer.", "It writes the reason to " + filepath.Join(dataFolder(), "helper.log") + ", or to: journalctl --user -u quillperch"}
	}
	return nil, &problem{exitDown, "not_ready", "The app opened but its control socket did not answer.", "Update the Mac app to a version with the control socket, or look at its window."}
}

func cmdShow(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "show [--raw]"); err != nil {
		return nil, err
	}
	d, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	if _, raw := opt["raw"]; raw {
		return saved(d.Revision, string(d.Raw), map[string]any{"state": d.Raw}), nil
	}
	now := d.at(x.now())
	today := now.Format(dateLayout)
	tasks, taskText := taskRows(d)
	timer, timerText := timerView(d, now)
	events := upcoming(d, today)
	var b strings.Builder
	fmt.Fprintf(&b, "Desk for %s\n%s%s", d.Day, taskText, timerText)
	if d.Day < today {
		b.WriteString("Today is " + today + ". The next priority or timer edit starts the new day.\n")
	}
	if d.ClockHold {
		b.WriteString("The desk is waiting for a clock check in the Mac app.\n")
	}
	fmt.Fprintf(&b, "View %s, theme %s, face %s, %s hour, %s, %s\n", d.View, d.Theme, d.Face, d.Format, d.Rotation, d.Pet)
	fmt.Fprintf(&b, "Quotes: %s", d.Quote)
	if d.Quote == "pick" {
		b.WriteString(" " + d.QuotePick)
	}
	if d.Wallpaper != "" {
		b.WriteString("\nWallpaper: " + d.Wallpaper)
	}
	for _, e := range events[:min(5, len(events))] {
		b.WriteString("\nEvent " + strings.Replace(e.Time, "T", " ", 1) + "  " + oneLine(e.Title))
	}
	if note := d.Journal[today]; note != "" {
		b.WriteString("\nNote: " + indent(note))
	}
	return saved(d.Revision, b.String(), map[string]any{
		"day": d.Day, "today": today, "clockCheck": d.ClockHold, "tasks": tasks, "timer": timer, "view": d.View, "theme": d.Theme, "face": d.Face,
		"format": d.Format, "slot": cmp.Or(d.Slot, "timer"), "dial": cmp.Or(d.Dial, "classic"), "digits": cmp.Or(d.Digits, "plain"), "hidden": len(strings.Fields(d.Hide)), "rotation": d.Rotation, "pet": d.Pet, "quote": d.Quote, "quotePick": d.QuotePick, "wallpaper": d.Wallpaper,
		"events": events, "note": d.Journal[today], "tomorrow": d.Tomorrow,
	}), nil
}

func cmdWatch(x *tool, pos []string, opt map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "watch [--once]"); err != nil {
		return nil, err
	}
	old, err := x.client.desk()
	if err != nil {
		return nil, err
	}
	for {
		var reply struct{ Revision revision }
		if err = x.client.json("GET", "/changes?after="+strconv.FormatUint(uint64(old.Revision), 10), nil, 35*time.Second, &reply); err != nil {
			return nil, err
		}
		if reply.Revision == old.Revision {
			// The app also answers early while it closes. Do not spin.
			time.Sleep(100 * time.Millisecond)
			continue
		}
		next, err := x.client.desk()
		if err != nil {
			return nil, err
		}
		names, values := difference(old.Raw, next.Raw)
		a := saved(next.Revision, fmt.Sprintf("%s  revision %d  %s", x.now().Format("15:04:05"), next.Revision, strings.Join(names, ", ")),
			map[string]any{"changed": names, "values": values})
		old = next
		if _, once := opt["once"]; once {
			return a, nil
		}
		if x.json {
			writeJSON(x.out, a.data)
		} else {
			fmt.Fprintln(x.out, a.text)
		}
	}
}

func difference(before, after []byte) ([]string, map[string]json.RawMessage) {
	var a, b map[string]json.RawMessage
	json.Unmarshal(before, &a)
	json.Unmarshal(after, &b)
	names, values := []string{}, map[string]json.RawMessage{}
	for k := range a {
		if b[k] == nil {
			names = append(names, k)
			values[k] = json.RawMessage("null")
		}
	}
	for k, v := range b {
		if !bytes.Equal(a[k], v) {
			names = append(names, k)
			values[k] = v
		}
	}
	sort.Strings(names)
	return names, values
}
