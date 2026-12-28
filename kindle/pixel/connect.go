package main

import (
	"fmt"
	"io"
	"strings"
	"time"
)

func connectCommand(action string) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, opt map[string]string) (*answer, error) {
		n := 1
		if action == "list" {
			n = 0
		}
		if err := count(pos, n, n, "connect "+action+" "+commands["connect "+action].args); err != nil {
			return nil, err
		}
		q := map[string]string{"action": action}
		if x.agent && action == "check" {
			q["action"] = "inspect"
		}
		if n != 0 {
			id := pos[0]
			q["id"] = id
			if x.agent && (action == "add" || action == "remove") {
				return nil, usage("Ask the person first. They can make this change on their Mac.")
			}
			if action == "pick" && opt["target"] == "" {
				return nil, usage("Choose an item with --target. See them with: pixel connect show " + id)
			}
			for _, key := range []string{"folder", "name", "target"} {
				q[key] = opt[key]
			}
			if action == "add" && (id == "ics" || id == "todoist" || id == "notion" && opt["target"] == "") {
				data, err := io.ReadAll(io.LimitReader(x.in, 8193))
				if err != nil || len(data) > 8192 || len(strings.TrimSpace(string(data))) == 0 {
					return nil, usage("Supply the private value on standard input.")
				}
				q["secret"] = strings.TrimSpace(string(data))
			}
		}
		var data map[string]any
		if err := x.client.json("POST", "/connect", encode(q), 42*time.Second, &data); err != nil {
			return nil, err
		}
		var out strings.Builder
		if rows, ok := data["connectors"].([]any); ok {
			for _, row := range rows {
				v, _ := row.(map[string]any)
				fmt.Fprintln(&out, v["id"], v["name"], v["status"])
			}
		} else if v, ok := data["connector"].(map[string]any); ok {
			fmt.Fprintln(&out, v["name"], v["status"])
			for _, k := range []string{"about", "share", "command", "remove", "target"} {
				if s, ok := v[k].(string); ok {
					fmt.Fprintln(&out, s)
				}
			}
			if notice, _ := v["notice"].(string); notice != "" {
				fmt.Fprintln(&out, notice)
			}
			fmt.Fprintln(&out, "Reads", v["read"])
			fmt.Fprintln(&out, "Writes", v["write"])
			if last, _ := v["last"].(float64); last > 0 {
				fmt.Fprintln(&out, "Last sync", time.Unix(int64(last), 0).Format(time.DateTime))
			}
			for _, k := range []string{"choices", "items"} {
				rows, _ := v[k].([]any)
				for _, row := range rows {
					item, _ := row.(map[string]any)
					fmt.Fprintln(&out, item["id"], item["name"])
				}
			}
		}
		return &answer{data, out.String()}, nil
	}
}
