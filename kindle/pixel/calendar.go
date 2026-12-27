package main

import (
	"fmt"
	"strings"
	"time"
)

type calendarRow struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account"`
	Shared  bool   `json:"shared"`
}

func calendarCommand(action string) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, _ map[string]string) (*answer, error) {
		q := map[string]string{"action": action}
		if action == "share" || action == "unshare" {
			if err := count(pos, 1, 1, "calendar "+action+" <name or id>"); err != nil {
				return nil, err
			}
			if _, err := text("calendar", pos[0], 512, false); err != nil {
				return nil, err
			}
			// Names may differ only by a space at the end, so pass it on as typed.
			q["target"] = pos[0]
		} else if err := count(pos, 0, 0, "calendar "+action); err != nil {
			return nil, err
		}
		var reply struct {
			Access    string
			Error     string
			Calendars []calendarRow
			Calendar  *calendarRow
		}
		if err := x.client.json("POST", "/calendar", encode(q), 14*time.Second, &reply); err != nil {
			return nil, err
		}
		switch reply.Error {
		case "ambiguous":
			return nil, refused("More than one calendar matches, so use account/name or the calendar ID.", "")
		case "missing":
			return nil, refused("No calendar matches that name or ID.", "")
		case "":
		default:
			return nil, refused("The Mac could not confirm that calendar request.", "")
		}
		data := map[string]any{"access": reply.Access}
		switch reply.Access {
		case "ask", "refused":
			if action != "allow" {
				return nil, refused("Quillperch needs calendar access on this Mac, so run pixel calendar allow.", "")
			}
			message := "Calendar access is off until you approve the macOS request."
			if reply.Access == "refused" {
				message = "Calendar access is off until you enable full access in System Settings."
			}
			return &answer{data, message}, nil
		case "allowed":
		default:
			return nil, internal("The Mac did not report calendar access.")
		}
		switch action {
		case "list":
			if reply.Calendars == nil {
				return nil, internal("The Mac did not return a calendar list.")
			}
			data["calendars"] = reply.Calendars
			var b strings.Builder
			account := ""
			for i, row := range reply.Calendars {
				if i == 0 || row.Account != account {
					account = row.Account
					fmt.Fprintln(&b, oneLine(account))
				}
				mark := " "
				if row.Shared {
					mark = "x"
				}
				fmt.Fprintf(&b, "  [%s] %s  %s\n", mark, oneLine(row.Name), oneLine(row.ID))
			}
			if b.Len() == 0 {
				b.WriteString("No calendars found on this Mac.")
			}
			return &answer{data, b.String()}, nil
		case "share", "unshare":
			row := reply.Calendar
			if row == nil || row.ID == "" || row.Shared != (action == "share") {
				return nil, internal("The Mac did not confirm the calendar choice.")
			}
			data["calendar"] = row
			word := "Shared "
			if !row.Shared {
				word = "Stopped sharing "
			}
			return &answer{data, word + oneLine(row.Account+"/"+row.Name)}, nil
		}
		return &answer{data, "Calendar access is on."}, nil
	}
}
