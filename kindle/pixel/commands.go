package main

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"strconv"
	"strings"
	"time"
)

var commands map[string]command

func init() {
	commands = map[string]command{
		"managed":           {"", "Show the rules set by your organisation", nil, cmdManaged},
		"setup":             {"[--dry-run] [--downgrade]", "Check, back up, install and pair the Kindle", map[string]bool{"dry-run": false, "downgrade": false}, cmdSetup},
		"uninstall":         {"[--delete-desk]", "Remove Quillperch from the Kindle and keep your desk unless confirmed", map[string]bool{"delete-desk": false}, cmdUninstall},
		"doctor":            {"", "Show a private Kindle report", nil, cmdDoctor},
		"screenshot":        {"[file.png]", "Save a picture of the Mac desk", nil, screenshot(false)},
		"kindle connect":    {"<user@host> [-o OPTION]... [-i IDENTITY]", "Check and save a trusted SSH connection", nil, cmdConnect},
		"kindle light":      {"<0-24|show>", "Set or read the Kindle light", nil, cmdLight},
		"login":             {"<on|off|status>", "Open Quillperch when you log in", nil, cmdLogin},
		"kindle status":     {"", "Check the Kindle and its desk", nil, kindleCommand("status")},
		"kindle open":       {"[--home]", "Open the desk from Kindle Home", map[string]bool{"home": false}, kindleCommand("open")},
		"kindle close":      {"", "Close the Kindle desk and check sleep is restored", nil, kindleCommand("close")},
		"kindle wake":       {"", "Wake the Kindle. A passcode still has to be typed on it", nil, kindleCommand("wake")},
		"kindle sleep":      {"", "Put the Kindle to sleep once its desk is closed", nil, kindleCommand("sleep")},
		"kindle pair":       {"", "Pair the desks and reopen them", nil, kindleCommand("pair")},
		"pair":              {"--code [--replace]", "Show a code to type on the Kindle and wait. --replace unpairs this Mac once a code can be shown", map[string]bool{"code": false, "replace": false}, cmdPair},
		"kindle unpair":     {"", "Remove pairing and reopen both desks", nil, kindleCommand("unpair")},
		"kindle screenshot": {"[file.png] [--open]", "Save a picture of the Kindle and optionally open it", map[string]bool{"open": false}, screenshot(true)},
		"status":            {"", "Is the app running, and is the Kindle in sync", nil, cmdStatus},
		"show":              {"[--raw]", "The desk: priorities, timer, look, events, today's note", map[string]bool{"raw": false}, cmdShow},
		"watch":             {"[--once]", "Print a line whenever the desk changes", map[string]bool{"once": false}, cmdWatch},
		"open":              {"", "Launch the Mac app and wait until it answers", nil, cmdOpen},
		"mcp":               {"", "Serve MCP tools over stdin and stdout", nil, cmdMCP},
		"version":           {"", "Print the tool version", nil, cmdVersion},
		"calendar status":   {"", "Check calendar access", nil, calendarCommand("status")},
		"calendar allow":    {"", "Ask macOS for calendar access or open Settings", nil, calendarCommand("allow")},
		"calendar list":     {"", "Show calendars by account and desk sharing", nil, calendarCommand("list")},
		"calendar share":    {"<name or id>", "Tick a calendar by name, account/name or ID", nil, calendarCommand("share")},
		"calendar unshare":  {"<name or id>", "Untick a calendar by name, account/name or ID", nil, calendarCommand("unshare")},
		"calendar show":     {"<calendar or title>", "Show a calendar or event on the desk again. Use desk for events added here", nil, cmdHide(false)},
		"calendar hide":     {"<calendar or title>", "Leave a calendar or event off the desk. The calendar page keeps it", nil, cmdHide(true)},
		"calendar today":    {"", "Today's events from the shared calendars", nil, cmdCalendar},

		"task list":   {"", "The four priorities", nil, cmdTaskList},
		"task set":    {"<1-4> <text>", "Write a priority, up to 56 characters", nil, cmdTaskSet},
		"task done":   {"<1-4>", "Tick a priority", nil, taskDone(true)},
		"task undone": {"<1-4>", "Untick a priority", nil, taskDone(false)},
		"task clear":  {"<1-4>", "Empty a priority", nil, cmdTaskClear},

		"timer start":  {"[1-600] [--rest] [--force]", "Start a new timer, or continue the selected one. 5 is a break", map[string]bool{"rest": false, "force": false}, cmdTimerStart},
		"timer pause":  {"", "Pause the timer", nil, timerCommand((*tool).pauseTimer)},
		"timer resume": {"", "Continue a paused timer", nil, timerCommand(func(x *tool) (revision, error) { return x.startTimer(0, false, false, true) })},
		"timer reset":  {"", "Stop and go back to the full time", nil, timerCommand((*tool).resetTimer)},

		"awake":  preference("awake", "awake", "Keep the Kindle awake", "auto", "always"),
		"focus":  {"5", "Start five minutes of focus", nil, cmdFocus},
		"park":   {"<text|->", "Save a thought for later. - reads stdin", nil, cmdPark},
		"next":   {"<1-4> <text>", "Set the next step for a priority", nil, cmdNext},
		"view":   preference("view", "view", "What fills the screen", "desk", "simple", "clock", "analogue", "wallpaper", "photo", "now"),
		"theme":  preference("theme", "theme", "The desk's style", "quiet", "press", "clean", "pixel", "auto", "shelf", "type", "blueprint", "botanical", "month"),
		"face":   preference("face", "face", "The clock face on the desk", "digital", "analogue", "both"),
		"slot":   preference("slot", "slot", "What sits under the priorities. auto shows the calendar until a timer runs", "timer", "calendar", "auto"),
		"dial":   preference("dial", "dial", "The round clock's design", "classic", "numbers", "roman", "railway", "dots", "minimal", "night"),
		"digits": preference("digits", "digits", "The digital clock's design", "plain", "flip", "segment", "pixel"),
		"format": preference("format", "format", "12 or 24 hour time", "12", "24"),
		"rotate": preference("rotation", "rotate", "Which way the desk is turned", "portrait", "left", "right"),
		"pet":    preference("pet", "pet", "The companion", "cat", "rabbit", "owl", "fox", "bear", "penguin", "frog"),

		"quote list":   {"", "Built-in quotes and your own", nil, cmdQuoteList},
		"quote set":    {"<off|mix|start|focus|steady|hard|mine|pick>", "Which quotes the desk shows", nil, cmdQuoteSet},
		"quote pick":   {"<id>", "Always show one quote", nil, cmdQuotePick},
		"quote add":    {"<text> [--by <name>] [--pick]", "Save your own quote, up to 160 characters", map[string]bool{"by": true, "pick": false}, cmdQuoteAdd},
		"quote remove": {"<id>", "Delete one of your quotes", nil, cmdQuoteRemove},

		"wallpaper list":   {"", "Built-in wallpapers and your own", nil, cmdWallpaperList},
		"wallpaper set":    {"<id|none> [--show]", "Choose the wallpaper. --show also opens that view", map[string]bool{"show": false}, cmdWallpaperSet},
		"wallpaper add":    {"<image file> [--name <name>] [--show]", "Convert a PNG, JPEG, GIF or HEIC and send it. --show also displays it", map[string]bool{"name": true, "show": false}, cmdWallpaperAdd},
		"wallpaper remove": {"<id>", "Take one of your wallpapers off the list", nil, cmdWallpaperRemove},

		"event list":   {"[--all]", "Events saved on the desk, from today on", map[string]bool{"all": false}, cmdEventList},
		"event add":    {"<date|today|tomorrow> <HH:MM> <title>", "Add an event", nil, cmdEventAdd},
		"event remove": {"<id>", "Remove an event", nil, cmdEventRemove},

		"notes dismiss": {"", "Hide notices about other copies", nil, notesCommand("dismiss")},

		"connect list": {"", "List connectors", nil, connectCommand("list")},

		"connect show": {"<id>", "Show access and choices", nil, connectCommand("show")},

		"connect check": {"<id>", "Check a connector", nil, connectCommand("check")},

		"connect add": {"<id> [--name <name>] [--target <id>] [--folder <path>]", "Connect using standard input for tokens and links", map[string]bool{"name": true, "target": true, "folder": true}, connectCommand("add")},

		"connect pick": {"<id> --target <item>", "Use an item from connect show, as a priority or a revision card", map[string]bool{"target": true}, connectCommand("pick")},

		"connect remove": {"<id> [--target <id>]", "Disconnect or remove a link", map[string]bool{"target": true}, connectCommand("remove")},

		"notes link":   {"<folder> [--daily <format>] [--inbox <file>] [--into-daily]", "Link a Markdown folder", map[string]bool{"daily": true, "inbox": true, "into-daily": false}, notesCommand("link")},
		"notes status": {"", "Check linked notes", nil, notesCommand("status")},
		"notes weekly": {"<on|off>", "Write a note each week of what you did", nil, notesCommand("weekly")},
		"notes unlink": {"", "Stop sharing with the folder", nil, notesCommand("unlink")},
		"notes pin":    {"<path>", "Read a note on the desk", nil, notesCommand("pin")},
		"notes unpin":  {"<path>", "Take a note off the desk", nil, notesCommand("unpin")},
		"note show":    {"[date]", "The note for a day", nil, cmdNoteShow},
		"archive list": {"", "Years that left the desk to keep it small", nil, cmdArchiveList},
		"archive show": {"<year>", "The notes and focus minutes of an archived year", nil, cmdArchiveShow},
		"note set":     {"<text|-> [--date <date>] [--append]", "Replace a day's note. - reads stdin, --append keeps what is there", map[string]bool{"date": true, "append": false}, cmdNoteSet},
		"plan show":    {"", "Tomorrow's priorities", nil, cmdPlanShow},
		"plan set":     {"<text> [<text> ...]", "Replace tomorrow's priorities, up to four", nil, cmdPlanSet},
		"parked list":  {"", "Thoughts you saved for later", nil, cmdParkedList},
		"parked done":  {"<id>", "Dismiss a saved thought", nil, cmdParkedDone},
		"parked move":  {"<id> <today|tomorrow> [title]", "Make a saved thought a priority, in the first empty place", nil, cmdParkedMove},
		"now":          {"<1-4>", "Choose the priority that the Now view shows", nil, cmdNow},
		"daily":        {"<on|off>", "Let the companion's look change through the day", nil, cmdDaily},
		"daylight":     {"<latitude> <longitude>|off", "The place for sunrise and sunset on the Kindle, to a tenth of a degree", nil, cmdDaylight},
		"quote next":   {"", "Show another quote today", nil, cmdQuoteNext},
		"sync":         {"", "Sync with the Kindle now", nil, cmdSync},
		"kept list":    {"", "Words that sync could not fit on the desk and kept for you", nil, cmdKeptList},
		"kept done":    {"<name>", "Put a kept entry away once you have read it", nil, cmdKeptDone},
		"pair remove":  {"", "Unpair this Mac from the Kindle", nil, cmdPairRemove},
		"backup":       {"[file.json]", "Save a backup of the desk, its pictures and old years", nil, cmdBackup},
		"restore":      {"<file.json> [--confirm <code>]", "Look into a backup. With its code, restore it. The present desk is kept", map[string]bool{"confirm": true}, cmdRestore},

		"card due":    {"", "Your own cards that are due", nil, cmdCardDue},
		"card review": {"<id> [again|hard|good]", "Show the answer to a card, or save how well you knew it", nil, cmdCardReview},
		"card list":   {"", "Your own revision cards", nil, cmdCardList},
		"card add":    {"<subject> <question> <answer>", "Add a revision card", nil, cmdCardAdd},
		"card remove": {"<id> | --subject <subject>", "Remove one card or all cards with this subject", map[string]bool{"subject": true}, cmdCardRemove},
		"card import": {"<file|-> [--subject <subject>] [--dry-run]", "Read CSV, TSV or Anki notes in plain text", map[string]bool{"subject": true, "dry-run": false}, cmdCardImport},
	}
}

func count(pos []string, low, high int, form string) error {
	if len(pos) < low || high >= 0 && len(pos) > high {
		return usage("Use: pixel " + form)
	}
	return nil
}

func saved(rev revision, text string, data map[string]any) *answer {
	if data == nil {
		data = map[string]any{}
	}
	data["revision"] = uint64(rev)
	return &answer{data, text}
}

func setting(name string, value any) op {
	return op{"kind": "SetPreference", "name": name, "value": value}
}

func (x *tool) set(ops ...op) (revision, error) {
	return x.change(func(*desk, time.Time) ([]op, bool, error) { return ops, false, nil })
}

func preference(field, name, about string, values ...string) command {
	form := "<" + strings.Join(values, "|") + ">"
	return command{form, about, nil, func(x *tool, pos []string, _ map[string]string) (*answer, error) {
		if len(pos) != 1 || !slices.Contains(values, pos[0]) {
			return nil, usage("Use: pixel " + name + " " + form)
		}
		rev, err := x.set(setting(field, pos[0]))
		if err != nil {
			return nil, err
		}
		return saved(rev, strings.ToUpper(name[:1])+name[1:]+": "+pos[0], map[string]any{field: pos[0]}), nil
	}}
}

// match accepts a full ID or a unique start of at least four characters.
func match(ids []string, want string) (string, error) {
	found := []string{}
	for _, id := range ids {
		if id == want {
			return id, nil
		}
		if len(want) >= 4 && strings.HasPrefix(id, want) {
			found = append(found, id)
		}
	}
	if len(found) == 1 {
		return found[0], nil
	}
	if len(found) > 1 {
		return "", refused("More than one ID starts with "+strconv.Quote(want)+".", "Use more of the ID.")
	}
	return "", refused("Nothing on the desk has the ID "+strconv.Quote(want)+".", "List the IDs first.")
}

func dayOf(s string, now time.Time) (string, error) {
	switch s {
	case "today", "":
		return now.Format(dateLayout), nil
	case "tomorrow":
		return now.AddDate(0, 0, 1).Format(dateLayout), nil
	}
	if t, err := time.Parse(dateLayout, s); err != nil || t.Format(dateLayout) != s {
		return "", usage("Write the date as YYYY-MM-DD, today or tomorrow.")
	}
	return s, nil
}

func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("system random source unavailable")
	}
	return hex.EncodeToString(b[:])
}
