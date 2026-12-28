package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

type oldYear struct {
	Journal map[string]string
	History map[string]int64
}

var errNoYear = errors.New("no such year")
var yearName = regexp.MustCompile("^[0-9]{4}$")

func (x *tool) archivedYear(year string) (oldYear, error) {
	var days oldYear
	raw, code, err := x.client.send("GET", "/archive/"+year, nil, 10*time.Second)
	if code == 404 {
		return days, errNoYear
	} else if err != nil {
		return days, err
	} else if json.Unmarshal(raw, &days) != nil {
		return days, internal("Quillperch sent an archive this tool cannot read.")
	}
	return days, nil
}

func cmdArchiveList(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "archive list"); err != nil {
		return nil, err
	}
	var reply struct{ Years []string }
	if err := x.client.json("GET", "/archive", nil, 10*time.Second, &reply); err != nil {
		return nil, err
	}
	text := strings.Join(reply.Years, "\n")
	if text == "" {
		text = "No archived years. Everything is still on the desk."
	}
	return &answer{map[string]any{"years": reply.Years}, text}, nil
}

func cmdArchiveShow(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 1, 1, "archive show <year>"); err != nil {
		return nil, err
	}
	if !yearName.MatchString(pos[0]) {
		return nil, usage("Give a year, such as 2024.")
	}
	days, err := x.archivedYear(pos[0])
	if errors.Is(err, errNoYear) {
		return nil, refused(pos[0]+" is not in the archive.", "pixel archive list shows the years that are.")
	} else if err != nil {
		return nil, err
	}
	dates := []string{}
	for day := range days.Journal {
		dates = append(dates, day)
	}
	for day := range days.History {
		dates = append(dates, day)
	}
	slices.Sort(dates)
	var lines []string
	for _, day := range slices.Compact(dates) {
		line := day
		if minutes := days.History[day]; minutes > 0 {
			line += fmt.Sprintf("  %d min", minutes)
		}
		if note := days.Journal[day]; note != "" {
			line += "\n      " + indent(note)
		}
		lines = append(lines, line)
	}
	return &answer{map[string]any{"year": pos[0], "journal": days.Journal, "history": days.History}, strings.Join(lines, "\n")}, nil
}
