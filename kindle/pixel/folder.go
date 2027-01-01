package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

func notesCommand(action string) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, opt map[string]string) (*answer, error) {
		// Text an agent reads could ask it to point the notes at any folder
		// and then write into a file there.
		if x.agent && (action == "link" || action == "unlink") {
			return nil, usage("Ask the person first. They can choose the folder on their Mac.")
		}
		n := 0
		if action == "link" || action == "pin" || action == "unpin" || action == "weekly" {
			n = 1
		}
		if err := count(pos, n, n, "notes "+action+" "+commands["notes "+action].args); err != nil {
			return nil, err
		}
		q := map[string]any{"action": action}
		if n != 0 {
			if strings.TrimSpace(pos[0]) == "" {
				return nil, usage("Choose a folder or note.")
			}
			if action == "weekly" && pos[0] != "on" && pos[0] != "off" {
				return nil, usage("Use: pixel notes weekly <on|off>")
			}
			if action == "link" {
				if x.agent && !filepath.IsAbs(pos[0]) {
					return nil, usage("Give the full folder path.")
				}
				path, err := filepath.Abs(pos[0])
				if err != nil {
					return nil, usage("Check the folder path.")
				}
				_, q["intoDaily"] = opt["into-daily"]
				q["folder"], q["daily"], q["inbox"] = path, opt["daily"], opt["inbox"]
			} else {
				q["path"] = pos[0]
			}
		}
		var data map[string]any
		if err := x.client.json("POST", "/notes", encode(q), 15*time.Second, &data); err != nil {
			return nil, err
		}
		message := "No notes folder is linked."
		if data["linked"] == true {
			message = "Folder: " + word(data, "folder") + "\nDaily note: " + word(data, "daily") + "\nInbox: " + word(data, "inbox")
			if weekly := word(data, "weekly"); weekly != "" {
				message += "\nWeekly note: " + weekly
			}
			if warning, ok := data["warning"].(string); ok {
				message += "\n" + warning
			}
			if template, ok := data["template"].(string); ok {
				message += "\nAdd this line to your daily template.\n" + template
			}
			pins, _ := data["pins"].([]any)
			for _, path := range pins {
				message += "\nPinned: " + fmt.Sprint(path)
			}
		}
		if problem, ok := data["problem"].(string); ok {
			message += "\n" + problem
		}
		return &answer{data, message}, nil
	}
}
