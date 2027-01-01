// Package managed reads the system rules shared by the desk and its command line.
package managed

import (
	"bytes"
	"encoding/json"
	"regexp"
	"slices"
	"unicode/utf8"
)

const Disabled = "Turned off by your organisation"

type Settings struct {
	Version     int      `json:"version"`
	Connectors  []string `json:"connectors"`
	Pairing     bool     `json:"pairing"`
	Markdown    bool     `json:"markdown"`
	MCP         bool     `json:"mcp"`
	Screenshots bool     `json:"screenshots"`
}

type Policy struct {
	Status string `json:"status"`
	Reason string `json:"reason,omitempty"`
	Settings
}

func (p Policy) Allows(id string) bool {
	if p.Connectors != nil && !slices.Contains(p.Connectors, id) {
		return false
	}
	switch id {
	case "notes":
		return p.Markdown
	case "calendars", "ics", "kitestring", "reminders", "todoist", "notion", "highlights":
		return true
	default:
		// The other rows set up clients of the same local tool server.
		return p.MCP
	}
}

func (p Policy) Message() string {
	if p.Reason != "" {
		return Disabled + ". " + p.Reason
	}
	return Disabled
}

func unrestricted(status string) Policy {
	return Policy{Status: status, Settings: Settings{Version: 1, Pairing: true, Markdown: true, MCP: true, Screenshots: true}}
}

func blocked(status, reason string) Policy {
	return Policy{Status: status, Reason: reason, Settings: Settings{Version: 1, Connectors: []string{}}}
}

// Decode exact names only. The standard struct decoder also accepts case
// variants and silently lets a second value replace the first.
func (s *Settings) fields() map[string]any {
	return map[string]any{
		"version": &s.Version, "connectors": &s.Connectors, "pairing": &s.Pairing,
		"markdown": &s.Markdown, "mcp": &s.MCP, "screenshots": &s.Screenshots,
	}
}

var connectorID = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

func parse(data []byte) Policy {
	bad := blocked("invalid", "The managed settings are invalid. Check the version, keys and values.")
	if !utf8.Valid(data) || !json.Valid(data) {
		return bad
	}
	d := json.NewDecoder(bytes.NewReader(data))
	if first, _ := d.Token(); first != json.Delim('{') {
		return bad
	}
	p := unrestricted("valid")
	fields := p.fields()
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return bad
		}
		name := key.(string)
		var raw json.RawMessage
		if fields[name] == nil || d.Decode(&raw) != nil || string(raw) == "null" || json.Unmarshal(raw, fields[name]) != nil {
			return bad
		}
		delete(fields, name)
	}
	if _, err := d.Token(); err != nil || p.Version != 1 {
		return bad
	}
	for _, id := range p.Connectors {
		if !connectorID.MatchString(id) {
			return bad
		}
	}
	return p
}
