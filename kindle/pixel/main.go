// Command pixel controls the study desk in the Mac app through its local
// socket. It never opens the desk files.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const version = "0.28.2"
const appID = "org.pixelcompanion.offline-pilot"

type tool struct {
	client *client
	now    func() time.Time
	in     io.Reader
	out    io.Writer
	launch func() error
	json   bool
	agent  bool // called through MCP
	quiet  bool // start the desk without showing it
}

// answer carries one result in both forms.
type answer struct {
	data map[string]any
	text string
}

// A command with several saves can report confirmed work on failure.
type partialSave struct {
	error
	report *answer
}

func (p *partialSave) Unwrap() error { return p.error }

type command struct {
	args, about string
	flags       map[string]bool // true takes a value
	run         func(x *tool, pos []string, opt map[string]string) (*answer, error)
}

func main() {
	x := &tool{now: time.Now, in: os.Stdin, out: os.Stdout}
	x.launch = func() error { return openMac("-b", appID) }
	if !mac {
		x.launch = x.startHelper
	}
	os.Exit(x.main(os.Args[1:], os.Stderr))
}

func (x *tool) main(args []string, stderr io.Writer) int {
	// Global flags may come first. After the command name parse handles them.
	socket := defaultSocket()
	for len(args) > 0 && strings.HasPrefix(args[0], "--") {
		if args[0] == "--json" {
			x.json = true
		} else if args[0] == "--socket" && len(args) > 1 {
			socket, args = args[1], args[1:]
		} else {
			break
		}
		args = args[1:]
	}
	x.client = newClient(socket)
	a, err := x.run(args)
	if err != nil {
		var p *problem
		if !errors.As(err, &p) {
			p = &problem{exitInternal, "internal", err.Error(), ""}
		}
		p = p.here()
		var partial *partialSave
		errors.As(err, &partial)
		if x.json {
			failure := map[string]any{}
			if partial != nil {
				failure = partial.report.data
			}
			failure["ok"], failure["error"] = false, p
			if p.Code == "unreachable" {
				failure["reachable"] = false
			}
			writeJSON(x.out, failure)
		} else {
			if partial != nil {
				fmt.Fprintln(stderr, strings.TrimRight(visible(partial.report.text), "\n"))
			}
			fmt.Fprintln(stderr, "pixel: "+visible(p.Message))
			if p.Hint != "" {
				fmt.Fprintln(stderr, visible(p.Hint))
			}
		}
		return p.Exit
	}
	if a == nil {
		return exitOK
	}
	if x.json {
		a.data["ok"] = true
		writeJSON(x.out, a.data)
	} else {
		fmt.Fprintln(x.out, strings.TrimRight(visible(a.text), "\n"))
	}
	return exitOK
}

func writeJSON(w io.Writer, v any) {
	w.Write(append(encode(v), '\n'))
}

// encode writes the characters visible removes as JSON escapes. Nothing is
// lost, and output shown in a terminal stays harmless.
func encode(v any) []byte {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	out := []byte{}
	for _, r := range strings.TrimSuffix(b.String(), "\n") {
		if hidden(r) {
			out = fmt.Appendf(out, "\\u%04x", r)
		} else {
			out = utf8.AppendRune(out, r)
		}
	}
	return out
}

// run finds the longest command name, so "task set" wins over "task".
func (x *tool) run(args []string) (*answer, error) {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		return help(args)
	}
	if args[0] == "--version" {
		args = []string{"version"}
	}
	name, rest := args[0], args[1:]
	if len(rest) > 0 {
		if _, ok := commands[name+" "+rest[0]]; ok {
			name, rest = name+" "+rest[0], rest[1:]
		}
	}
	c, ok := commands[name]
	if !ok {
		var near []string
		for k := range commands {
			if strings.HasPrefix(k, args[0]+" ") {
				near = append(near, k)
			}
		}
		sort.Strings(near)
		if near != nil {
			return nil, usage("Use one of: pixel " + strings.Join(near, ", pixel "))
		}
		return nil, usage("Unknown command " + strconv.Quote(args[0]) + ". Run: pixel help")
	}
	pos, opt := []string{}, map[string]string{}
	for i := 0; i < len(rest); i++ {
		arg := rest[i]
		if arg == "--" {
			pos = append(pos, rest[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "--") {
			pos = append(pos, arg)
			continue
		}
		flag, value, joined := strings.Cut(arg[2:], "=")
		takes, known := c.flags[flag]
		switch {
		case flag == "json" && !joined:
			x.json = true
			continue
		case flag == "help":
			return help([]string{"help", name})
		case flag == "socket":
			takes, known = true, true
		}
		if !known || joined && !takes {
			return nil, usage("Unknown option --" + flag + ". Put -- before text that starts with two dashes.")
		}
		if takes && !joined {
			if i++; i == len(rest) {
				return nil, usage("--" + flag + " needs a value.")
			}
			value = rest[i]
		}
		if flag == "socket" {
			x.client = newClient(value)
			continue
		}
		opt[flag] = value
	}
	if err := commandBlocked(name, pos, x.agent); err != nil {
		return nil, err
	}
	return c.run(x, pos, opt)
}

func help(args []string) (*answer, error) {
	want := ""
	if len(args) > 1 {
		want = strings.Join(args[1:], " ")
	}
	names := []string{}
	width := 0
	for name, c := range commands {
		if want == "" || name == want || strings.HasPrefix(name, want+" ") {
			names = append(names, name)
			width = max(width, len(name)+len(c.args)+1)
		}
	}
	if len(names) == 0 {
		return nil, usage("Unknown command " + strconv.Quote(want) + ". Run: pixel help")
	}
	sort.Strings(names)
	list := []map[string]string{}
	var b strings.Builder
	b.WriteString(here("pixel controls the Quillperch desk on this Mac and its paired Kindle.\n\n"))
	for _, name := range names {
		c := commands[name]
		fmt.Fprintf(&b, "  pixel %-*s  %s\n", width, strings.TrimSpace(name+" "+c.args), here(c.about))
		list = append(list, map[string]string{"command": name, "args": c.args, "about": here(c.about)})
	}
	b.WriteString("\nEvery command accepts --json and --socket <path>.\nExit codes: 0 done, 1 internal, 2 bad input, 3 app not running, 4 refused, 5 clock check, 6 not saved.")
	return &answer{map[string]any{"commands": list}, b.String()}, nil
}

// hidden finds control characters, extra line separators and marks that change
// the direction of text. Line breaks and tabs are allowed.
func hidden(r rune) bool {
	return r != '\n' && r != '\t' && unicode.IsControl(r) || r >= 0x2028 && r <= 0x202E || r >= 0x2066 && r <= 0x2069 ||
		r == 0x061C || r == 0x200E || r == 0x200F
}

// visible keeps saved text from steering a terminal.
func visible(s string) string {
	return strings.Map(func(r rune) rune {
		if hidden(r) {
			return -1
		}
		return r
	}, s)
}

// oneLine keeps a saved field on its own row, so a title cannot pretend to be
// the next one. indent does the same for a note, which may have several lines.
func oneLine(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r == '\r' {
			return ' '
		}
		return r
	}, s)
}
func indent(s string) string { return strings.ReplaceAll(s, "\n", "\n      ") }

// text checks one field the way the desk measures it, in UTF-16 units.
func text(field, s string, limit int, lines bool) (string, error) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if s == "" {
		return "", usage("The " + field + " is empty.")
	}
	if !utf8.ValidString(s) {
		return "", usage("The " + field + " is not valid text.")
	}
	units := 0
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && (r == '\n' || r == '\t')) {
			return "", usage("The " + field + " contains a line break or control character.")
		}
		units++
		if r > 0xFFFF {
			units++
		}
	}
	if units > limit {
		return "", usage(fmt.Sprintf("The %s has %d characters. The limit is %d.", field, units, limit))
	}
	return s, nil
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }
