package main

import (
	"fmt"
	"strings"

	"kindle-desk/panel/internal/managed"
)

var currentPolicy = managed.Load

func cmdManaged(_ *tool, pos []string, _ map[string]string) (*answer, error) {
	if err := count(pos, 0, 0, "managed"); err != nil {
		return nil, err
	}
	p := currentPolicy()
	ids := strings.Join(p.Connectors, ", ")
	if p.Connectors == nil {
		ids = "all"
	} else if ids == "" {
		ids = "none"
	}
	var out strings.Builder
	fmt.Fprintln(&out, "Managed settings", p.Status)
	if p.Reason != "" {
		fmt.Fprintln(&out, p.Reason)
	}
	fmt.Fprintln(&out, "Connectors", ids)
	show := func(name string, yes bool) {
		if yes {
			fmt.Fprintln(&out, name, "allowed")
		} else {
			fmt.Fprintln(&out, name, "off")
		}
	}
	show("Kindle pairing and sync", p.Pairing)
	show("Markdown folder", p.Allows("notes"))
	show("MCP", p.MCP)
	show("Screenshots", p.Screenshots)
	return &answer{map[string]any{
		"status": p.Status, "reason": p.Reason, "version": p.Version, "connectors": p.Connectors,
		"pairing": p.Pairing, "markdown": p.Allows("notes"), "mcp": p.MCP, "screenshots": p.Screenshots,
	}, out.String()}, nil
}

// Check before a command reads a secret, opens a device or changes a file.
// Each tool call also comes through here, even in a long-lived session.
func commandBlocked(name string, pos []string, agent bool) error {
	p := currentPolicy()
	allowed := true
	if (agent || name == "mcp") && !p.MCP {
		return refused(p.Message(), "")
	}
	switch {
	case name == "pair" || name == "kindle pair" || name == "setup" || name == "sync":
		allowed = p.Pairing
	case name == "screenshot" || name == "kindle screenshot":
		allowed = p.Screenshots
	case strings.HasPrefix(name, "notes "):
		allowed = p.Allows("notes")
	case strings.HasPrefix(name, "connect ") && len(pos) > 0:
		allowed = p.Allows(pos[0])
	case strings.HasPrefix(name, "calendar ") && name != "calendar hide" && name != "calendar show":
		allowed = p.Allows("calendars") || name == "calendar today" && p.Allows("ics")
	}
	if !allowed {
		return refused(p.Message(), "")
	}
	return nil
}
