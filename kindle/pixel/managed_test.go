package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"kindle-desk/panel/internal/managed"
)

func TestManagedCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PIXEL_SOCKET", "")
	old := currentPolicy
	defer func() { currentPolicy = old }()
	p := managed.Policy{Status: "untrusted", Reason: "The file cannot be trusted.", Settings: managed.Settings{Version: 1, Connectors: []string{}}}
	currentPolicy = func() managed.Policy { return p }
	var out, bad bytes.Buffer
	x := &tool{out: &out}
	if x.main([]string{"managed"}, &bad) != 0 || !strings.Contains(out.String(), p.Reason) || !strings.Contains(out.String(), "none") {
		t.Fatal(out.String(), bad.String())
	}
	out.Reset()
	var got map[string]any
	if x.main([]string{"managed", "--json"}, &bad) != 0 || json.Unmarshal(out.Bytes(), &got) != nil || got["status"] != p.Status || got["reason"] != p.Reason || got["pairing"] != false || got["mcp"] != false || got["screenshots"] != false || got["markdown"] != false || len(got["connectors"].([]any)) != 0 {
		t.Fatal(out.String(), bad.String())
	}
	// Replace the command bodies. No device, service or socket is needed.
	for _, argv := range []string{"pair --code --replace", "kindle pair", "setup", "sync", "mcp", "screenshot", "kindle screenshot", "notes link folder", "notes status", "calendar share work", "connect check reminders", "connect add notes", "connect show ics"} {
		args := strings.Fields(argv)
		name := args[0]
		if len(args) > 1 {
			if _, ok := commands[name+" "+args[1]]; ok {
				name += " " + args[1]
			}
		}
		c := commands[name]
		stub := c
		stub.run = func(*tool, []string, map[string]string) (*answer, error) { t.Fatalf("%s ran", name); return nil, nil }
		commands[name] = stub
		_, err := x.run(args)
		commands[name] = c
		if err == nil || !strings.Contains(err.Error(), p.Reason) {
			t.Errorf("%q: %v", argv, err)
		}
	}
	x.agent = true
	if _, err := x.run([]string{"version"}); err == nil {
		t.Error("running tool session ignored new rule")
	}
	x.agent = false
	if _, err := x.run([]string{"version"}); err != nil {
		t.Error(err)
	}
	p = managed.Policy{Status: "valid", Settings: managed.Settings{Connectors: []string{"notes", "ics"}, Pairing: true, MCP: true, Screenshots: true}}
	if commandBlocked("notes link", nil, false) == nil || commandBlocked("connect add", []string{"notes"}, false) == nil || commandBlocked("connect show", []string{"ics"}, false) != nil || commandBlocked("note set", nil, false) != nil || commandBlocked("calendar hide", nil, false) != nil {
		t.Error("wrong scope for folder, connector or local edits")
	}
}
