package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConnectCommands(t *testing.T) {
	f := open(t, nil)
	f.ok("connect", "list")
	f.ok("connect", "show", "notes")
	f.ok("connect", "add", "notes", "--folder", t.TempDir())
	f.ok("connect", "check", "notes")
	f.ok("connect", "remove", "notes")
	f.fails(exitUsage, "connect", "add", "todoist", "private")
	for _, action := range []string{"add", "remove", "show", "check", "list"} {
		args := `"id":"notes",`
		if action == "list" {
			args = ""
		}
		r := f.mcp(hello, fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_connect","arguments":{%s"action":%q}}}`, args, action))
		got := fmt.Sprint(r[1])
		if action == "add" || action == "remove" {
			if !strings.Contains(got, "Ask the person first") {
				t.Fatal(got)
			}
		} else if !strings.Contains(got, "untrusted") {
			t.Fatal(got)
		}
	}
}

func TestConnectHighlightsCommand(t *testing.T) {
	f := open(t, nil)
	f.ok("connect", "add", "highlights")
	if got := fmt.Sprint(f.ok("connect", "show", "highlights")); !strings.Contains(got, "Open the desk on your Kindle") {
		t.Fatal(got)
	}
	f.fails(exitUsage, "connect", "pick", "highlights")
	f.fails(exitRefused, "connect", "pick", "highlights", "--target", "missing")
	f.ok("connect", "remove", "highlights")
}

func TestConnectMCPMarksData(t *testing.T) {
	f := open(t, map[string]any{"tasks": []string{"<Read>", "", "", ""}})
	r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_show","arguments":{}}}`)
	result := r[1]["result"].(map[string]any)
	text := result["content"].([]any)[0].(map[string]any)["text"].(string)
	if strings.Contains(text, "<Read>") || !strings.Contains(text, "untrusted") {
		t.Fatal("saved text needs escaping and a data label")
	}
}

// Tools that can also change something returned saved text without the label.
func TestEveryMCPResultMarksData(t *testing.T) {
	f := open(t, nil)
	for _, call := range []string{`"desk_note","arguments":{"action":"show"}`, `"desk_card","arguments":{"action":"list"}`, `"desk_event","arguments":{"action":"list"}`} {
		r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":`+call+`}}`)
		if got := fmt.Sprint(r[1]); strings.Contains(got, "isError") || !strings.Contains(got, "untrusted") {
			t.Fatal(got)
		}
	}
}

func TestConnectICSWithoutMacPermission(t *testing.T) {
	f := open(t, nil)
	if err := os.WriteFile(filepath.Join(f.dir, "refused"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	feed := fmt.Sprintf(`{"asof":%d,"calendars":[{"id":"ics:test","name":"Classes","account":"Calendar link"},{"id":"local","name":"Private","account":"Mac"}],"events":[{"calendar":"ics:test","id":"event1","title":"Read","start":%d,"end":%d,"allDay":false},{"calendar":"local","id":"event2","title":"Private","start":%d,"end":%d,"allDay":false}]}`, now, now, now+900, now, now+900)
	if _, _, err := newClient(f.socket).send("PUT", "/agenda", []byte(feed), time.Second*5); err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(f.ok("calendar", "today"))
	if !strings.Contains(got, "Read") || strings.Contains(got, "Private") {
		t.Fatal("link must be independent of calendar access")
	}
	if !strings.Contains(got, "Mac calendars could not be read.") {
		t.Error(got)
	}
	r := f.mcp(hello, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"desk_calendar","arguments":{}}}`)
	if got := fmt.Sprint(r[1]); !strings.Contains(got, "Mac calendars could not be read.") || !strings.Contains(got, "Read") || strings.Contains(got, "Private") {
		t.Fatal(got)
	}
}

// Text an agent reads can ask it to point the notes folder at any folder and
// then write there, or to change which Kindle the Mac trusts. Those changes
// are for the person, as adding a connector already was.
func TestAgentCannotChooseFoldersOrPairing(t *testing.T) {
	f := open(t, nil)
	folder := t.TempDir()
	inbox := filepath.Join(folder, "AGENTS.md")
	if err := os.WriteFile(inbox, []byte("keep\n"), 0600); err != nil {
		t.Fatal(err)
	}
	call := func(name, arguments string) string {
		r := f.mcp(hello, fmt.Sprintf(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":%q,"arguments":{%s}}}`, name, arguments))
		return fmt.Sprint(r[1])
	}
	for _, c := range [][2]string{
		{"desk_notes", fmt.Sprintf(`"action":"link","folder":%q,"inbox":"AGENTS.md"`, folder)},
		{"desk_notes", `"action":"unlink"`},
		{"desk_kindle", `"action":"connect","host":"root@192.0.2.1","options":["UserKnownHostsFile=/dev/null"]`},
		{"desk_kindle", `"action":"pair"`},
		{"desk_kindle", `"action":"unpair"`},
	} {
		if got := call(c[0], c[1]); !strings.Contains(got, "Ask the person first") {
			t.Fatal(c, got)
		}
	}
	call("desk_park", `"text":"written by someone else"`)
	if data, _ := os.ReadFile(inbox); string(data) != "keep\n" {
		t.Fatal("the file was written:", string(data))
	}
	// The person can still do all of it from the command line.
	f.ok("notes", "link", folder)
	f.ok("notes", "unlink")
}
