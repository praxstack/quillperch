package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type nativeResult struct {
	Enabled                   *bool
	Access, Error             string
	Calendars, Choices, Items []connectChoice
	Last                      int64
}

// Reuse the private request and reply channels owned by the Mac window.
// Only local identifiers cross this bridge. Credentials never do.
func nativeClient(path string) func(string, string, string) (nativeResult, error) {
	client := http.Client{Timeout: 13 * time.Second, Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}}
	return func(kind, action, target string) (nativeResult, error) {
		q := map[string]string{"action": action}
		if target != "" {
			q["target"] = target
		}
		var result nativeResult
		res, err := client.Post("http://pixel/"+kind, "application/json", bytes.NewReader(encoded(q)))
		if err != nil {
			return result, errConnect
		}
		defer res.Body.Close()
		if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&result) != nil || result.Error != "" {
			return result, errConnect
		}
		return result, nil
	}
}

func (c *connector) calendars(action, target string) error {
	result, err := c.native("calendar", action, target)
	if err != nil {
		return errConnect
	}
	if action == "allow" {
		c.cfg.Pending = result.Access == "ask"
	}
	if action != "status" {
		return nil
	}
	c.view.Choices = nil
	c.view.Last = 0
	c.view.Notice = ""
	c.view.Enabled = result.Enabled != nil && *result.Enabled
	if result.Enabled == nil {
		// Older windows report shared calendars instead of a switch.
		c.view.Enabled = slices.ContainsFunc(result.Calendars, func(x connectChoice) bool { return x.Shared })
	} else if !c.view.Enabled {
		c.cfg.Pending = false
		return nil
	} else if result.Access == "allowed" {
		result, err = c.native("calendar", "list", "")
		if err != nil {
			return errConnect
		}
	}
	c.cfg.Pending = result.Access == "ask" && (c.view.Enabled || c.cfg.Pending)
	if c.cfg.Pending {
		c.view.Notice = permissionNotice
		return nil
	}
	if result.Access != "allowed" && c.view.Enabled {
		return errConnect
	}
	if c.view.Enabled {
		c.view.Status = "connected"
	}
	c.view.Choices = result.Calendars
	c.view.Last = result.Last
	return nil
}

func (c *connector) installed() bool {
	for _, dir := range []string{"/Applications", filepath.Join(c.home, "Applications")} {
		for _, name := range []string{"Kitestring", "KiteString"} {
			if info, err := os.Stat(filepath.Join(dir, name+".app", "Contents", "MacOS", name)); err == nil && info.Mode().IsRegular() {
				return true
			}
		}
	}
	return false
}

func (a *app) timerAllowed() bool {
	return currentPolicy().Allows("kitestring") && (a.connectors == nil || !a.connectors.desktop || a.connectors.byID("kitestring").snapshot.Load().Status == "connected")
}

var codexSection = regexp.MustCompile(`(?m)^\s*\[mcp_servers\.(?:"pixel-desk"|'pixel-desk'|pixel-desk)\]\s*(?:#.*)?$`)
var pixelProgram = regexp.MustCompile(`^(?:.*[/\\])?pixel(?:\.exe)?$`)
var codexPixel = regexp.MustCompile(`(?m)^\s*command\s*=\s*["'](?:[^"'\n]*[/\\])?pixel(?:\.exe)?["']\s*(?:#.*)?$`)
var codexArgs = regexp.MustCompile(`(?m)^\s*args\s*=\s*\[\s*["']mcp["']\s*,?\s*\]\s*(?:#.*)?$`)
var codexDisabled = regexp.MustCompile(`(?m)^\s*enabled\s*=\s*false\b`)

func (c *connector) agentSetup() error {
	c.cfg.Enabled = false
	claude := c.view.ID == "claude"
	file := filepath.Join(c.home, ".codex", "config.toml")
	if claude {
		file = filepath.Join(c.home, ".claude.json")
	}
	data, err := readBounded(file, 8<<20)
	if os.IsNotExist(err) {
		c.view.Status = "not installed"
		return nil
	}
	if err != nil {
		return errConnect
	}
	if claude {
		var setup struct {
			MCPServers map[string]struct {
				Command string
				Args    []string
			}
		}
		if json.Unmarshal(data, &setup) != nil {
			return errConnect
		}
		server, ok := setup.MCPServers["pixel-desk"]
		if !ok {
			return nil
		}
		c.cfg.Enabled = pixelProgram.MatchString(server.Command) && slices.Equal(server.Args, []string{"mcp"})
	} else {
		pos := codexSection.FindIndex(data)
		if pos == nil {
			return nil
		}
		section, _, _ := strings.Cut(string(data[pos[1]:]), "\n[")
		c.cfg.Enabled = codexPixel.MatchString(section) && codexArgs.MatchString(section) && !codexDisabled.MatchString(section)
	}
	if !c.cfg.Enabled {
		return errConnect
	}
	return nil
}

// The existing notes status also performs a two way sync. A read only tool
// must never deliver a capture or change the desk as a side effect.
func (c *connector) inspectNotes() (map[string]any, error) {
	raw, err := readBounded(filepath.Join(c.app.dir, "notes.json"), noteSettingsSize)
	if os.IsNotExist(err) {
		return nil, nil
	}
	var link noteLink
	if err != nil || json.Unmarshal(raw, &link) != nil {
		return nil, errConnect
	}
	if link.Folder == "" {
		return nil, nil
	}
	status := map[string]any{"linked": true, "folder": link.Folder}
	if link.Weekly {
		status["weekly"] = true
	}
	if _, _, err := link.checkPaths(markdownFolder(link.Folder), deskNow()); err != nil {
		status["problem"] = true
	}
	return status, nil
}

// Look only at the usual roots and their immediate children. Never open
// notes or follow a shortcut while offering a folder.
func (r *registry) suggestedFolder() string {
	if r.home == "" {
		return ""
	}
	vault := func(path string) bool {
		info, err := os.Lstat(filepath.Join(path, ".obsidian"))
		return err == nil && info.IsDir()
	}
	for _, dir := range []string{"Library/Mobile Documents/iCloud~md~obsidian/Documents", "Documents/Obsidian", "Obsidian", "Documents", "Desktop"} {
		root := filepath.Join(r.home, dir)
		info, err := os.Lstat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		if vault(root) {
			return root
		}
		entries, _ := os.ReadDir(root)
		for _, entry := range entries {
			if entry.IsDir() && !strings.HasPrefix(entry.Name(), ".") {
				path := filepath.Join(root, entry.Name())
				if vault(path) {
					return path
				}
			}
		}
	}
	return ""
}
