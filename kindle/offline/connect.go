package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kindle-desk/panel/internal/store"
)

const connectorHeader = "X-Pixel-Connectors"
const attention = "needs attention"
const permissionNotice = "Allow access on your Mac, then choose Check now."

var errConnect = errors.New("Check the connection and try again.")
var errChoice = errors.New("Choose an item from the list.")

type connectRequest struct{ Action, ID, Name, Folder, Secret, Target string }
type connectChoice struct {
	due     string
	ID      string `json:"id"`
	Name    string `json:"name"`
	Account string `json:"account,omitempty"`
	Shared  bool   `json:"shared,omitempty"`
	Last    int64  `json:"last,omitempty"`
}

type connectorView struct {
	linked     [4]string       // Private slot occupancy for picks from another source.
	Suggestion string          `json:"suggestion,omitempty"`
	Path       string          `json:"path,omitempty"`
	CanRemove  bool            `json:"canRemove,omitempty"`
	Skipped    int             `json:"-"`
	Notice     string          `json:"notice,omitempty"`
	ID         string          `json:"id"`
	Name       string          `json:"name"`
	About      string          `json:"about,omitempty"`
	Read       string          `json:"read,omitempty"`
	Write      string          `json:"write,omitempty"`
	Share      string          `json:"share,omitempty"`
	Status     string          `json:"status"`
	Last       int64           `json:"last"`
	Enabled    bool            `json:"enabled,omitempty"`
	Target     string          `json:"target,omitempty"`
	Weekly     bool            `json:"weekly,omitempty"`
	Choices    []connectChoice `json:"choices,omitempty"`
	Items      []connectChoice `json:"items,omitempty"`
	Command    string          `json:"command,omitempty"`
	Remove     string          `json:"remove,omitempty"`
}

type connectorSettings struct {
	Pending bool `json:",omitempty"`
	Enabled bool
	Last    int64
	Target  string
	Links   []feedLink
	Picks   []taskPick
}

type connector struct {
	*registry
	mu         sync.Mutex
	view       connectorView
	snapshot   atomic.Pointer[connectorView]
	cfg        connectorSettings
	file, base string
	fetch      func(string) (string, error)
	next       time.Time
	failures   int
	linkTries  map[string]linkTry
	damaged    bool
	recovered  atomic.Bool
	inspecting bool
}

type registry struct {
	app     *app
	rows    []*connector
	home    string
	desktop bool
	key     func(action, id, value string) (string, error)
	native  func(kind, action, target string) (nativeResult, error)
	feedMu  sync.Mutex
	feeds   []feedLink
}

func newConnectors(a *app) *registry {
	r := &registry{app: a, key: connectorKey}
	r.home, _ = os.UserHomeDir()
	local := "Only your paired Kindle receives the selected desk content."
	add := func(id, name, about, read, write, share string) *connector {
		if a != nil && a.headless && slices.Contains([]string{"calendars", "kitestring", "reminders"}, id) || id == "notes" && !notesHere {
			return nil // only the Mac app can ask for the first three
		}
		c := &connector{registry: r, view: connectorView{ID: id, Name: name, About: about, Read: read, Write: write, Share: share, Status: "off"}}
		if a != nil && id != "calendars" {
			c.file = filepath.Join(a.dir, "connector-"+id+".json")
			data, err := readBounded(c.file, 8<<20)
			if !os.IsNotExist(err) && (err != nil || !deskDecode(data, &c.cfg)) {
				c.cfg = connectorSettings{}
				if info, statErr := os.Lstat(c.file); statErr == nil && info.Mode().IsRegular() && store.Rename(c.file, c.file+".damaged-"+secret()[:12]) == nil {
					c.recovered.Store(true)
				} else {
					c.damaged = true
					c.view.Status = attention
				}
			}
		}
		c.publish()
		r.rows = append(r.rows, c)
		return c
	}
	add("calendars", "Calendars on this Mac", "Choose iCloud, Google, Outlook or Exchange calendars.", "Calendar names and selected event titles and times", "Nothing", local)
	links := add("ics", "Calendar link", "Follow a calendar by its private link.", "Event titles and times", "Nothing", here("This Mac requests the link from its provider and shares events only with your paired Kindle."))
	r.feeds = slices.Clone(links.cfg.Links)
	add("notes", "Obsidian or Markdown", "Keep notes and priorities in a folder.", "Daily note, inbox and pinned notes", "Desk section and inbox", "Your paired Kindle receives desk content and your folder may also sync through its own service.")
	add("highlights", "Kindle highlights", "Keep what you mark in books, and revise it.", "Highlights and notes in My Clippings on your Kindle", "Adds a note for each book, and the cards you choose", here("This Mac keeps a copy. Highlights go to your notes folder, which may also sync through its own service. AI tools you connect can read the newest 30."))
	if a != nil {
		a.marks.on = r.byID("highlights").cfg.Enabled
	}
	add("kitestring", "KiteString", "Keep one timer in both apps.", "Focus and break times", "Starts, pauses, resets and counts the desk timer", local)
	add("reminders", "Apple Reminders", "Pick priorities from one list.", "List names and open reminders", "Completes reminders you tick", "Apple Reminders syncs completed items through your account and priorities go to your paired Kindle.")
	add("todoist", "Todoist", "Pick from today’s tasks.", "Today’s open tasks", "Completes tasks you tick", "Todoist receives your token and ticks and your paired Kindle receives chosen priorities.").base = "https://api.todoist.com/api/v1"
	add("notion", "Notion", "Pick today’s tasks from one database.", "Database names and today’s open tasks", "Ticks the Done box", "Notion receives your token and ticks and your paired Kindle receives chosen priorities.").base = "https://api.notion.com/v1"
	for _, id := range []string{"claude", "codex"} {
		name, flags, remove := "Codex", "", "codex mcp remove pixel-desk"
		if id == "claude" {
			name, flags, remove = "Claude Code", "--scope user --transport stdio ", "claude mcp remove --scope user pixel-desk"
		}
		c := add(id, name, "Use desk tools in "+name+".", "Local tool setup", "Nothing during setup", "Desk content you request through tools may go to "+name+".")
		pixel := `"$HOME/.local/bin/pixel"`
		if runtime.GOOS == "windows" {
			pixel = `"$env:LOCALAPPDATA\Programs\Quillperch\pixel.exe"`
		}
		c.view.Command = id + " mcp add " + flags + "pixel-desk -- " + pixel + " mcp"
		c.view.Remove = remove
		c.publish()
	}
	return r
}

func (r *registry) byID(id string) *connector {
	for _, c := range r.rows {
		if c.view.ID == id {
			return c
		}
	}
	return nil
}

func (c *connector) publish() {
	v := c.view
	if v.ID != "calendars" {
		v.Enabled, v.Last, v.Target = c.cfg.Enabled, c.cfg.Last, c.cfg.Target
	}
	v.Choices = slices.Clone(v.Choices)
	v.Items = slices.Clone(v.Items)
	for _, p := range c.cfg.Picks {
		if !p.Waiting && p.Index >= 0 && p.Index < len(v.linked) {
			v.linked[p.Index] = p.Text
		}
	}
	c.snapshot.Store(&v)
}

func connectorDelay(n int) time.Duration { return min(time.Hour, 15*time.Second<<min(n-1, 8)) }
func (c *connector) save() error {
	if c.view.ID == "calendars" {
		return nil
	}
	if c.damaged {
		return errSave
	}
	return replaceFile(c.file, encoded(c.cfg))
}

func (c *connector) network() bool {
	return c.view.ID == "ics" || c.view.ID == "todoist" || c.view.ID == "notion"
}

func (c *connector) refresh(deliver bool) {
	c.refreshLinks(deliver, c.cfg.Links)
}

func (c *connector) refreshLinks(deliver bool, links []feedLink) {
	if c.damaged || !c.permitted() {
		return
	}
	c.view.Status = "off"
	period := 5 * time.Minute
	var err error
	switch c.view.ID {
	case "calendars":
		err = c.calendars("status", "")
		if c.cfg.Pending {
			period = 10 * time.Second
		}
	case "notes":
		period = 10 * time.Second
		var result map[string]any
		if deliver {
			result, err = c.app.notes(noteRequest{Action: "status"})
		} else {
			result, err = c.inspectNotes()
		}
		if err == nil {
			c.cfg.Enabled = result["linked"] == true
			c.cfg.Target, _ = result["folder"].(string)
			c.view.Weekly = result["weekly"] != nil
			if result["problem"] != nil {
				err = errConnect
			}
		}
	case "highlights":
		period = 10 * time.Second
		if c.cfg.Enabled {
			err = c.readHighlights()
		}
	case "kitestring":
		if !c.installed() {
			c.view.Status = "not installed"
		}
	case "claude", "codex":
		err = c.agentSetup()
	case "ics":
		if c.cfg.Enabled {
			err = c.readLinks(links, deliver)
		}
	default:
		if c.cfg.Enabled || c.cfg.Pending {
			period = time.Minute
			if deliver {
				err = c.deliver()
			}
			err = errors.Join(err, c.tasks())
		}
	}
	if err == nil && c.view.Status == "off" && c.cfg.Enabled {
		c.view.Status = "connected"
	}
	if err != nil {
		c.view.Status = attention
		c.failures++
		if c.network() {
			period = connectorDelay(c.failures)
		}
		if err == errLink {
			period = c.nextLink()
		}
	} else {
		c.failures = 0
		if c.view.Status == "connected" && c.view.ID != "calendars" && c.view.ID != "ics" && c.view.ID != "highlights" && (c.view.ID != "notes" || deliver) {
			c.cfg.Last = time.Now().Unix()
		}
	}
	c.next = time.Now().Add(period)
	if !c.inspecting && (c.cfg.Enabled || c.snapshot.Load().Enabled) {
		if c.save() != nil {
			c.view.Status = attention
		}
	}
	c.publish()
}

func (r *registry) start() {
	for _, c := range r.rows {
		go func() {
			interval := 5 * time.Second
			if c.view.ID == "notes" {
				interval = 10 * time.Second
			}
			tick := time.NewTicker(interval)
			defer tick.Stop()
			for {
				if c.mu.TryLock() {
					if c.view.ID == "notes" || time.Now().After(c.next) {
						c.refresh(true)
					} else if c.cfg.Enabled && len(c.cfg.Picks) > 0 && c.failures == 0 {
						if err := c.deliver(); err != nil {
							c.failures++
							if c.network() {
								c.next = time.Now().Add(connectorDelay(c.failures))
							}
							c.view.Status = attention
						}
						c.publish()
					}
					c.mu.Unlock()
				}
				select {
				case <-tick.C:
				case <-r.app.done:
					return
				case <-r.app.leaving:
					return
				}
			}
		}()
	}
}

func (c *connector) connect(q connectRequest) error {
	switch c.view.ID {
	case "calendars":
		return c.calendars("allow", "")
	case "notes":
		if q.Folder == "" {
			return errors.New("Enter the full folder path.")
		}
		if c.cfg.Enabled {
			return errors.New("Disconnect before choosing another folder.")
		}
		if _, err := c.app.notes(noteRequest{Action: "link", Folder: q.Folder}); err != nil {
			return errConnect
		}
		c.cfg.Last = time.Now().Unix()
	case "kitestring":
		if !c.installed() {
			return errors.New("Install KiteString first.")
		}
	case "highlights": // The app starts to accept them once this is saved.
	case "ics":
		return c.addLink(q)
	case "reminders", "todoist", "notion":
		if q.Target != "" {
			if !c.cfg.Enabled || !hasChoice(c.view.Choices, q.Target) {
				return errChoice
			}
			if c.cfg.Target != q.Target {
				c.cfg.Picks = nil
				c.view.Items = nil
			}
			c.cfg.Target = q.Target
		} else if c.view.ID == "reminders" {
			result, err := c.native("reminders", "allow", "")
			if err != nil {
				return errConnect
			}
			c.cfg.Pending = result.Access == "ask"
			if c.cfg.Pending {
				return nil
			}
			if result.Access != "allowed" {
				return errConnect
			}
		} else {
			if strings.TrimSpace(q.Secret) == "" || strings.ContainsAny(q.Secret, "\r\n") {
				return errors.New("Enter a personal token.")
			}
			if c.cfg.Enabled {
				return errors.New("Disconnect before changing the token.")
			}
			if _, err := c.key("put", c.view.ID, q.Secret); err != nil {
				return errConnect
			}
		}
	default:
		return nil
	}
	c.cfg.Enabled = true
	return nil
}

func hasChoice(rows []connectChoice, id string) bool {
	return slices.ContainsFunc(rows, func(row connectChoice) bool { return row.ID == id && id != "" })
}

func (c *connector) disconnect(target string) error {
	switch c.view.ID {
	case "notes":
		if _, err := c.app.notes(noteRequest{Action: "unlink"}); err != nil {
			return errConnect
		}
	case "calendars":
		if err := c.calendars("disconnect", ""); err != nil {
			return err
		}
		c.view.Enabled = false
		c.view.Last = 0
	case "highlights":
		if c.app.highlightsOn(false) != nil {
			return errConnect
		}
	case "ics":
		return c.removeLink(target)
	case "todoist", "notion":
		if _, err := c.key("delete", c.view.ID, ""); err != nil {
			return errConnect
		}
	case "claude", "codex":
		return nil
	}
	c.cfg = connectorSettings{}
	c.view.Notice = ""
	c.view.Items = nil
	c.view.Choices = nil
	return nil
}

func (c *connector) act(q connectRequest) error {
	if !c.mu.TryLock() {
		return errors.New("A check is in progress. Try again shortly.")
	}
	defer c.mu.Unlock()
	if c.damaged {
		return errConnect
	}
	var err error
	switch q.Action {
	case "add":
		err = c.connect(q)
	case "remove":
		err = c.disconnect(q.Target)
	case "check":
	case "pick":
		if c.view.ID == "highlights" {
			if err = c.pickHighlight(q.Target); err == nil {
				c.refresh(false)
			}
			return err
		}
		return c.pick(q.Target)
	case "weekly":
		if c.view.ID != "notes" {
			return errChoice
		}
		if _, err := c.app.notes(noteRequest{Action: "weekly", Path: q.Target}); err != nil {
			return err
		}
	case "share", "unshare", "account":
		if c.view.ID != "calendars" || q.Action != "account" && !hasChoice(c.view.Choices, q.Target) {
			return errChoice
		}
		err = c.calendars(q.Action, q.Target)
	default:
		return errChoice
	}
	if err != nil {
		return err
	}
	if q.Action != "check" && c.save() != nil {
		if c.view.ID == "highlights" && q.Action == "add" {
			c.cfg.Enabled = c.app.highlightsAccepted()
		}
		return errConnect
	}
	if c.view.ID == "highlights" && q.Action == "add" {
		c.app.highlightsOn(true)
	}
	if q.Action == "add" && c.cfg.Pending {
		c.view.Notice = permissionNotice
		c.next = time.Now().Add(10 * time.Second)
		c.publish()
		return nil
	}
	if q.Action == "remove" && c.view.ID != "claude" && c.view.ID != "codex" {
		c.view.Status = "off"
		if c.cfg.Enabled {
			c.view.Status = "connected"
		}
		c.publish()
		return nil
	}
	if q.Action == "add" && c.view.ID == "ics" {
		c.refreshLinks(false, c.cfg.Links[len(c.cfg.Links)-1:])
	} else {
		c.refresh(false)
	}
	return nil
}

// A task notice lasts until the next list or detail, even across refreshes.
func (c *connector) shown() connectorView {
	v := *c.snapshot.Load()
	if v.Notice == "" || v.Notice == permissionNotice || v.ID == "ics" || v.ID == "highlights" {
		return v
	}
	if !c.mu.TryLock() {
		v.Notice = ""
		return v
	}
	defer c.mu.Unlock()
	v = *c.snapshot.Load()
	if v.Notice != "" && v.Notice != permissionNotice {
		c.view.Notice = ""
		c.publish()
	}
	return v
}

func (a *app) serveConnect(w http.ResponseWriter, r *http.Request) {
	body, ok := controlBody(w, r, 16<<10)
	if !ok {
		return
	}
	var q connectRequest
	if json.Unmarshal(body, &q) != nil || a.recovery != nil {
		controlFail(w, 422, "Check the request.")
		return
	}
	if q.Action == "list" {
		rows := []connectorView{}
		if a.connectors != nil {
			for _, c := range a.connectors.rows {
				v := c.shown()
				row := connectorView{ID: v.ID, Name: v.Name, About: v.About, Notice: v.Notice, Status: v.Status, Last: v.Last}
				if c.recovered.Swap(false) {
					row.Notice = "The damaged settings were set aside. Nothing is connected here."
				}
				rows = append(rows, row)
			}
		} else {
			status := a.readerConnectors.Load()
			for _, c := range newConnectors(nil).rows {
				v := connectorView{ID: c.view.ID, Name: c.view.Name, Status: "off"}
				if status != nil && (*status)[v.ID] != "" {
					v.Status = (*status)[v.ID]
					if v.ID == "ics" {
						v.Notice = (*status)["skipped"]
					}
				}
				rows = append(rows, v)
			}
		}
		controlReply(w, managedList(a.connectors != nil, rows))
		return
	}
	if a.connectors == nil {
		controlFail(w, 403, "Connect on your Mac")
		return
	}
	if denyManaged(w, connectorAccess(q.ID)) {
		return
	}
	c := a.connectors.byID(q.ID)
	if c == nil {
		controlFail(w, 422, "Choose a connector.")
		return
	}
	if q.Action != "show" {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(40 * time.Second))
	}
	if q.Action == "inspect" && !c.damaged {
		// Probe an isolated copy. In particular, never publish a feed, reset a
		// retry or deliver pending edits on behalf of an MCP client.
		if !c.mu.TryLock() {
			controlFail(w, 503, "busy")
			return
		}
		probe := &connector{registry: c.registry, view: c.view, cfg: c.cfg, base: c.base, fetch: c.fetch, damaged: c.damaged, inspecting: true}
		probe.cfg.Links = slices.Clone(c.cfg.Links)
		defer c.mu.Unlock()
		probe.refresh(false)
		controlReply(w, map[string]any{"connector": probe.snapshot.Load()})
		return
	}
	suggest := q.Action == "suggest" && q.ID == "notes" && c.desktop && r.URL.Path == "/v2/connect"
	if q.Action != "show" && !suggest {
		if err := c.act(q); err != nil {
			controlFail(w, 422, err.Error())
			return
		}
	}
	v := c.shown()
	if v.ID == "notes" {
		v.Path = v.Target
		if v.Path == "" && suggest {
			v.Suggestion = c.suggestedFolder()
			v.Path = v.Suggestion
		}
		home := c.home
		if v.Path != "" && !strings.HasPrefix(v.Path, home+"/") {
			home, _ = filepath.EvalSymlinks(home)
		}
		if home != "" && strings.HasPrefix(v.Path, home+"/") {
			v.Path = "~" + strings.TrimPrefix(v.Path, home)
		}
	}
	if (q.Action == "show" || q.Action == "check") && !v.Enabled && (v.ID == "todoist" || v.ID == "notion") {
		key, err := c.key("get", v.ID, "")
		v.CanRemove = err == nil && key != ""
	}
	controlReply(w, map[string]any{"connector": v})
}

func (a *app) connectorStatus() string {
	if a.connectors == nil {
		return ""
	}
	var fields []string
	for _, c := range a.connectors.rows {
		v := managedStatus(c.snapshot.Load())
		fields = append(fields, v.ID+"="+v.Status)
		if v.Skipped > 0 {
			fields = append(fields, "skipped="+strconv.Itoa(v.Skipped))
		}
	}
	return strings.Join(fields, ",")
}

func (a *app) takeConnectorStatus(value string) {
	if value == "" || len(value) > 512 {
		return
	}
	rows := map[string]string{}
	for _, field := range strings.Split(value, ",") {
		id, status, _ := strings.Cut(field, "=")
		if id == "skipped" {
			n, _ := strconv.Atoi(status)
			rows[id] = repeatNotice(n)
			continue
		}
		switch status {
		case "off", "connected", attention, "not installed", managedOff:
			rows[id] = status
		}
	}
	a.readerConnectors.Store(&rows)
}
