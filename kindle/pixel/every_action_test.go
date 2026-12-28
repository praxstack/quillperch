package main

import (
	"bytes"
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Every action on the page has a command. This list names it, or says after a
// dash why there is none. The tests below take the actions from the helper's own
// source, so a new one fails here until it has an entry.
var pageEdits = map[string]string{
	"AddCapture": "park", "DoneCapture": "parked done", "SetNext": "next",
	"SetPriority": "task set", "SetDone": "task done", "PlanTomorrow": "plan set",
	"SaveNote": "note set", "AddCard": "card add", "GradeCard": "card review",
	"AddEvent": "event add", "RemoveEvent": "event remove",
	"AddWallpaper": "wallpaper add", "RemoveWallpaper": "wallpaper remove",
	"AddQuote": "quote add", "RemoveQuote": "quote remove",
	"Start": "timer start", "Pause": "timer pause", "Reset": "timer reset",

	"RestartShown":   "- the page notes that it showed its own message",
	"NextDay":        "- a new day starts by itself, also before a command's edit",
	"Finish":         "- a timer ends by itself, also before a command's edit",
	"SampleClock":    "- sent with every timer command",
	"IdentifyEvents": "- sent before the first event edit on a desk from an old version",
	"SaveDraft":      "- half-typed words belong to the page they are typed on",
	"DiscardDraft":   "- half-typed words belong to the page they are typed on",
	"HoldClock":      "- only a person at the desk can confirm a date",
	"Follow":         "- KiteString moves this timer",
}

var pageSettings = map[string]string{
	"pet": "pet", "theme": "theme", "format": "format", "face": "face", "fixed": "daily",
	"rotation": "rotate", "quote": "quote set", "quoteStep": "quote next", "quotePick": "quote pick",
	"solar": "daylight", "awake": "awake", "view": "view", "nowIndex": "now", "wallpaper": "wallpaper set",
	"slot": "slot", "dial": "dial", "digits": "digits", "hide": "calendar hide",

	"pixelDefaultApplied": "- the page notes that it set up a new desk",
}

// Requests other than edits. A word after a space is the request's own action.
var pageRequests = map[string]string{
	"/v2/commands": "task set", "/v2/drafts": "- half-typed words belong to the page they are typed on",
	"/v2/changes": "watch", "/v2/refresh": "show", "/v2/agenda": "calendar today", "/v2/archive": "archive list",
	"/v2/asset": "wallpaper add", "/v2/asset/": "- pictures for the page to draw", "/v2/kept": "kept list", "/v2/light": "kindle light",
	"/v2/exit": "kindle close", "/v2/clock": "- the page checks its own clock",
	"/v2/finger":  "- where a finger is on the Kindle's screen",
	"/v2/health":  "- the launcher checks the helper",
	"/v2/lease":   "- the page says that it is still open",
	"/v2/session": "open", "/v2/start": "- creates the first desk on a Kindle, after a person read the choice",
	"/v2/newer": "- opens a recovered desk on the recovery page", "/v2/view": "- the page fetches itself",

	"/v2/peer": "status", "/v2/peer now": "sync", "/v2/peer picture": "kindle screenshot",
	"/v2/peer report": "setup", "/v2/peer back": "setup",

	"/v2/pair": "status", "/v2/pair code": "- a person types the code on the Kindle",
	"/v2/pair stop": "- Control-C ends pixel pair", "/v2/pair unpair": "pair remove",
	"/v2/connect":     "connect list",
	"/v2/connect add": "connect add", "/v2/connect remove": "connect remove", "/v2/connect check": "connect check",
	"/v2/connect pick": "connect pick", "/v2/connect weekly": "notes weekly", "/v2/connect share": "calendar share", "/v2/connect unshare": "calendar unshare",
	"/v2/connect account": "- opens the Mac's own account settings",

	"/v2/delivery": "- the older one-way copy to a second Mac, which needs a person's consent each time",
}

func pageSource(t *testing.T, file string) string {
	t.Helper()
	data, err := os.ReadFile("../offline/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestEveryPageActionHasACommand(t *testing.T) {
	check := func(what string, found []string, listed map[string]string) {
		t.Helper()
		if len(found) < 3 {
			t.Fatal("the source of the "+what+" moved", found)
		}
		for _, name := range found {
			command, ok := listed[name]
			if !ok {
				t.Errorf("The page has the %s %q. Add a pixel command for it, or the reason why it has none.", what, name)
			} else if _, ok = commands[command]; !ok && !strings.HasPrefix(command, "- ") {
				t.Errorf("%s %q names the command %q, which does not exist.", what, name, command)
			}
		}
		for name := range listed {
			if !slices.Contains(found, name) {
				t.Errorf("The page no longer has the %s %q.", what, name)
			}
		}
	}

	kinds, settings := editSource(t)
	kinds = slices.DeleteFunc(kinds, func(kind string) bool { return kind == "SetPreference" }) // the settings below
	check("edit", kinds, pageEdits)
	check("setting", settings, pageSettings)

	routes := regexp.MustCompile(`"(/v2/[a-z/]+)"`)
	seen := map[string]bool{}
	for _, file := range []string{"main.go", "apply.go"} {
		for _, m := range routes.FindAllStringSubmatch(pageSource(t, file), -1) {
			seen[m[1]] = true
		}
	}
	delete(seen, "/v2/")
	for _, m := range regexp.MustCompile(`string\(body\) == "([a-z]+)"`).FindAllStringSubmatch(pageSource(t, "apply.go"), -1) {
		seen["/v2/peer "+m[1]] = true
	}
	for _, part := range [][3]string{{"connect.go", "func (c *connector) act(", "/v2/connect "}, {"pair_reader.go", "func (a *app) servePair(", "/v2/pair "}} {
		_, act, _ := strings.Cut(pageSource(t, part[0]), part[1])
		act, _, _ = strings.Cut(act, "\n}\n")
		for _, line := range regexp.MustCompile(`(?m)^\tcase (.*):$`).FindAllStringSubmatch(act, -1) {
			for _, m := range regexp.MustCompile(`"([a-z]+)"`).FindAllStringSubmatch(line[1], -1) {
				seen[part[2]+m[1]] = true
			}
		}
	}
	requests := []string{}
	for name := range seen {
		requests = append(requests, name)
	}
	slices.Sort(requests)
	check("request", requests, pageRequests)
}

// editSource reads the names that fields.edit accepts.
func editSource(t *testing.T) (kinds, settings []string) {
	t.Helper()
	file, err := parser.ParseFile(token.NewFileSet(), "edits.go", pageSource(t, "edits.go"), 0)
	if err != nil {
		t.Fatal(err)
	}
	literal := func(e ast.Expr) string {
		if l, ok := e.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			return s
		}
		return ""
	}
	for _, d := range file.Decls {
		f, ok := d.(*ast.FuncDecl)
		if !ok || f.Name.Name != "edit" {
			continue
		}
		for _, stmt := range f.Body.List {
			s, ok := stmt.(*ast.SwitchStmt)
			if !ok {
				continue
			}
			for _, c := range s.Body.List {
				for _, e := range c.(*ast.CaseClause).List {
					kinds = append(kinds, literal(e))
				}
			}
		}
		ast.Inspect(f, func(n ast.Node) bool {
			if c, ok := n.(*ast.CallExpr); ok {
				if name, ok := c.Fun.(*ast.Ident); ok && name.Name == "deskEnum" {
					for _, e := range c.Args[1:] {
						settings = append(settings, literal(e))
					}
				}
			}
			return true
		})
	}
	return kinds, settings
}

// The list above could name the wrong command. This runs them on a real helper
// and reads the edits on their way.
func TestCommandsSendTheirPageAction(t *testing.T) {
	f := open(t, nil)
	var mu sync.Mutex
	sent := map[string]bool{}
	helper := newClient(f.socket).http.Transport
	proxy := &httputil.ReverseProxy{Transport: helper, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(&url.URL{Scheme: "http", Host: "pixel"})
	}}
	between := *f
	between.socket = filepath.Join(f.dir, "between.sock")
	ln, err := net.Listen("unix", between.socket)
	if err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var batch []struct{ Kind, Name string }
		if r.URL.Path == "/ops" && json.Unmarshal(body, &batch) == nil {
			mu.Lock()
			for _, o := range batch {
				if sent[o.Kind] = true; o.Kind == "SetPreference" {
					sent[o.Kind+" "+o.Name] = true
				}
			}
			mu.Unlock()
		}
		proxy.ServeHTTP(w, r)
	})}
	go server.Serve(ln)
	defer server.Close()

	run := func(command, action string, args ...string) reply {
		t.Helper()
		mu.Lock()
		clear(sent)
		mu.Unlock()
		r := between.ok(append(strings.Fields(command), args...)...)
		mu.Lock()
		defer mu.Unlock()
		if !sent[action] {
			t.Error("pixel", command, "sent", sent, "and not", action)
		}
		return r
	}
	done := map[string]bool{}
	edit := func(kind string, args ...string) reply {
		t.Helper()
		done[kind] = true
		return run(pageEdits[kind], kind, args...)
	}
	set := func(name string, args ...string) {
		t.Helper()
		done[name] = true
		run(pageSettings[name], "SetPreference "+name, args...)
	}

	edit("SetPriority", "1", "Read")
	edit("SetDone", "1")
	edit("SetPriority", "2", "Write")
	edit("SetNext", "2", "Open the file")
	edit("PlanTomorrow", "Rest")
	edit("SaveNote", "Words")
	edit("AddCapture", "Call home")
	edit("DoneCapture", f.ok("parked", "list")["parked"].([]any)[0].(map[string]any)["id"].(string))
	edit("AddCard", "S", "Q", "A")
	edit("GradeCard", f.ok("card", "list")["cards"].([]any)[0].(map[string]any)["id"].(string), "good")
	edit("RemoveEvent", edit("AddEvent", "today", "10:00", "Talk")["event"].(map[string]any)["id"].(string))
	edit("Start", "25")
	edit("Pause")
	edit("Start")
	edit("Reset")
	line := edit("AddQuote", "Mine")["id"].(string)
	set("quotePick", line)
	set("quote", "mix")
	set("quoteStep")
	edit("RemoveQuote", line)
	picture := filepath.Join(f.dir, "a.png")
	var png8 bytes.Buffer
	png.Encode(&png8, photo(30, 40))
	os.WriteFile(picture, png8.Bytes(), 0600)
	paper := edit("AddWallpaper", picture)["id"].(string)
	set("wallpaper", paper)
	edit("RemoveWallpaper", paper)
	for name, value := range map[string]string{"pet": "owl", "theme": "press", "format": "12", "face": "both", "fixed": "off",
		"rotation": "left", "awake": "always", "view": "clock", "slot": "auto", "dial": "dots", "digits": "flip", "hide": "desk"} {
		set(name, value)
	}
	set("nowIndex", "2")
	set("solar", "51.5", "-0.1")
	for _, listed := range []map[string]string{pageEdits, pageSettings} {
		for name, command := range listed {
			if !strings.HasPrefix(command, "- ") && !done[name] {
				t.Error("not tried:", name)
			}
		}
	}
}
