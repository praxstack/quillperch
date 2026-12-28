package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Exit codes are part of the interface. docs/CLI.md lists them.
const (
	exitOK       = 0
	exitInternal = 1
	exitUsage    = 2
	exitDown     = 3
	exitRefused  = 4
	exitClock    = 5
	exitUnsaved  = 6
)

type problem struct {
	Exit    int    `json:"-"`
	Code    string `json:"code"`
	Message string `json:"message"`
	Hint    string `json:"hint,omitempty"`
}

func (p *problem) Error() string { return p.Message }

func usage(message string) error { return &problem{exitUsage, "bad_input", message, ""} }
func refused(message, hint string) error {
	return &problem{exitRefused, "refused", message, hint}
}
func internal(message string) error { return &problem{exitInternal, "internal", message, ""} }

var errUnfit = errors.New("edit does not fit")
var errMoved = errors.New("desk changed since it was read")

const maxReply = 8 << 20
const maxSocketPath = 103

type client struct {
	path string
	http *http.Client
}

func defaultSocket() string {
	if path := os.Getenv("PIXEL_SOCKET"); path != "" {
		return path
	}
	return filepath.Join(dataFolder(), "control.sock")
}

func newClient(path string) *client {
	dialer := net.Dialer{Timeout: 3 * time.Second}
	return &client{path, &http.Client{Transport: &http.Transport{
		DialContext:     func(ctx context.Context, _, _ string) (net.Conn, error) { return dialDesk(ctx, dialer, path) },
		MaxIdleConns:    2,
		IdleConnTimeout: 10 * time.Second,
	}}}
}

// send returns the reply body. It never retries by itself: a lost reply can
// follow a saved edit.
func (c *client) send(method, path string, body []byte, limit time.Duration) ([]byte, int, error) {
	if len(c.path) > maxSocketPath {
		return nil, 0, usage("The socket path is longer than the 103 bytes that every system allows.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, method, "http://pixel"+path, bytes.NewReader(body))
	if err != nil {
		return nil, 0, internal("Could not build the request.")
	}
	bringKey(r, c.path)
	reply, err := c.http.Do(r)
	if err != nil {
		if notRunning(err) {
			return nil, 0, &problem{exitDown, "not_running", "Quillperch is not running on this Mac.", "Start it with: pixel open"}
		}
		if method == "GET" {
			return nil, 0, &problem{exitDown, "no_reply", "Quillperch did not answer.", "Try again. If it keeps failing, quit the app and run: pixel open"}
		}
		return nil, 0, &problem{exitUnsaved, "unconfirmed", "The connection ended before the save was confirmed.", "Check the desk with: pixel show"}
	}
	defer reply.Body.Close()
	data, err := io.ReadAll(io.LimitReader(reply.Body, maxReply+1))
	if err != nil || len(data) > maxReply {
		return nil, 0, &problem{exitUnsaved, "unconfirmed", "The reply from Quillperch was cut short.", "Check the desk with: pixel show"}
	}
	switch reply.StatusCode {
	case 200, 204:
		return data, reply.StatusCode, nil
	case 409:
		return nil, 409, errMoved
	case 501:
		return nil, 501, refused("Only Quillperch on a Mac can do that.", "The helper on this computer keeps the desk and syncs it with your Kindle.")
	case 422:
		if path == "/notes" || path == "/connect" || path == "/pair" || path == "/backup" {
			var why struct{ Error string }
			if json.Unmarshal(data, &why) == nil && why.Error != "" {
				return nil, 422, refused(why.Error, "")
			}
		}
		if bytes.Contains(data, []byte(`"picture"`)) {
			return nil, 422, refused("That picture is not on this Mac.", "It may still be on its way from the Kindle. Try again, or add it with: pixel wallpaper add")
		}
		return nil, 422, errUnfit
	case 413:
		return nil, 413, usage("That is too large for the desk.")
	case 503:
		if strings.HasPrefix(path, "/archive/") {
			return nil, 503, refused("That year could not be read.", "Its file is in the archive folder beside your desk. Keep it, and restore a backup to read the year.")
		}
		var why struct{ Error string }
		json.Unmarshal(data, &why)
		switch why.Error {
		case "window":
			return nil, 503, refused("The Mac desk window is busy or not ready.", "")
		case "recovery":
			return nil, 503, &problem{exitUnsaved, "needs_attention", "The desk cannot be read safely and is closed to edits.", "Open the Mac app and follow its recovery screen."}
		case "busy":
			return nil, 503, &problem{exitUnsaved, "busy", "Too many programs are watching the desk.", "Stop one and try again."}
		}
		return nil, 503, &problem{exitUnsaved, "unsaved", "The desk could not save that edit.", "Check free space and the Mac app, then try again."}
	}
	return nil, reply.StatusCode, internal("Quillperch answered with status " + strconv.Itoa(reply.StatusCode) + ". The app and this tool may be different versions.")
}

func (c *client) json(method, path string, body []byte, limit time.Duration, v any) error {
	data, _, err := c.send(method, path, body, limit)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, v) != nil {
		return internal("Quillperch sent a reply this tool cannot read.")
	}
	return nil
}

type revision uint64

func (r *revision) UnmarshalJSON(data []byte) error {
	n, err := strconv.ParseUint(string(bytes.Trim(data, `"`)), 10, 64)
	*r = revision(n)
	return err
}

type status struct {
	NotesProblem string   `json:"notesProblem"`
	Version      string   `json:"version"`
	Revision     revision `json:"revision"`
	Peer         struct {
		State    string   `json:"state"`
		LastSync int64    `json:"lastSync"`
		Held     []string `json:"held,omitempty"`
	} `json:"peer"`
}

type event struct {
	ID    string `json:"id,omitempty"`
	Time  string `json:"time"`
	Title string `json:"title"`
}
type quote struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	By   string `json:"by"`
	Set  string `json:"set,omitempty"`
}
type wallpaper struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type plan struct {
	Date  string   `json:"date"`
	Tasks []string `json:"tasks"`
}

type desk struct {
	Step0, Step1, Step2, Step3 nextStep
	Captures                   []parkedThought `json:"captures"`

	Revision    revision                   `json:"-"`
	Raw         json.RawMessage            `json:"-"`
	Offset      *int                       `json:"-"` // the app's seconds east of UTC
	Day         string                     `json:"day"`
	Tasks       []string                   `json:"tasks"`
	Done        []bool                     `json:"done"` // null reads as not done
	Duration    int64                      `json:"duration"`
	Left        int64                      `json:"left"`
	End         int64                      `json:"end"`
	Rest        bool                       `json:"rest"`
	Follow      json.RawMessage            `json:"follow"` // mirrored from another app
	Count       int64                      `json:"count"`
	History     map[string]int64           `json:"history"`
	Journal     map[string]string          `json:"journal"`
	Archived    string                     `json:"archived"` // the last day that moved to the archive
	Events      []event                    `json:"events"`
	Extra       [][]string                 `json:"extra"`
	Reviews     map[string]cardReview      `json:"reviews"`
	CardSources map[string]int             `json:"cardSources"`
	Awake       string                     `json:"awake"`
	Drafts      map[string]json.RawMessage `json:"drafts"`
	NowIndex    int                        `json:"nowIndex"`
	QuoteStep   int                        `json:"quoteStep"`
	Tomorrow    *plan                      `json:"tomorrow"`
	ClockHold   bool                       `json:"clockHold"`
	Trusted     int64                      `json:"lastTrustedMs"`
	Theme       string                     `json:"theme"`
	Pet         string                     `json:"pet"`
	Face        string                     `json:"face"`
	Format      string                     `json:"format"`
	Slot        string                     `json:"slot"`
	Dial        string                     `json:"dial"`
	Digits      string                     `json:"digits"`
	Hide        string                     `json:"hide"`
	Rotation    string                     `json:"rotation"`
	View        string                     `json:"view"`
	Quote       string                     `json:"quote"`
	QuotePick   string                     `json:"quotePick"`
	MyQuotes    []quote                    `json:"myQuotes"`
	Wallpaper   string                     `json:"wallpaper"`
	Wallpapers  []wallpaper                `json:"wallpapers"`
}

// at reads the time on the app's clock face. The app decides which day it is,
// and a shell can run with another time zone.
func (d *desk) at(now time.Time) time.Time {
	if _, mine := now.Zone(); d.Offset != nil && *d.Offset != mine {
		return now.In(time.FixedZone("", *d.Offset))
	}
	return now
}

func (d *desk) done(i int) bool { return i < len(d.Done) && d.Done[i] }

func (c *client) desk() (*desk, error) {
	var reply struct {
		Revision revision
		State    json.RawMessage
		Offset   *int
	}
	if err := c.json("GET", "/state", nil, 10*time.Second, &reply); err != nil {
		return nil, err
	}
	d := &desk{Revision: reply.Revision, Raw: reply.State, Offset: reply.Offset}
	if json.Unmarshal(reply.State, d) != nil || len(d.Tasks) != 4 {
		return nil, internal("Quillperch sent a desk this tool cannot read.")
	}
	fill := func(s *string, value string) {
		if *s == "" {
			*s = value
		}
	}
	fill(&d.View, "desk")
	fill(&d.Face, "digital")
	fill(&d.Format, "24")
	fill(&d.Rotation, "portrait")
	fill(&d.Quote, "off")
	return d, nil
}

type op map[string]any

var patience = 20 * time.Second // shorter in tests

// change reads the desk, asks step for the next batch and sends it with the
// revision it was worked out from. If anyone else saved in between, the app
// refuses the batch and it is worked out again. Nothing is ever written over
// an edit this tool has not seen.
func (x *tool) change(step func(d *desk, now time.Time) (ops []op, more bool, err error)) (revision, error) {
	repeated := false
	for stop := time.Now().Add(patience); time.Now().Before(stop); {
		d, err := x.client.desk()
		if err != nil {
			return 0, err
		}
		ops, more, err := step(d, d.at(x.now()))
		if err != nil {
			return 0, err
		}
		if len(ops) == 0 {
			return d.Revision, nil
		}
		body, err := json.Marshal(ops)
		if err != nil {
			return 0, internal("Could not write the edit.")
		}
		var reply struct{ Revision revision }
		err = x.client.json("POST", "/ops?base="+strconv.FormatUint(uint64(d.Revision), 10), body, 10*time.Second, &reply)
		switch {
		case errors.Is(err, errMoved):
			// Different waits let one of several writers finish.
			time.Sleep(time.Duration(rand.IntN(30)+1) * time.Millisecond)
			continue
		case errors.Is(err, errUnfit) && !repeated:
			// Midnight can pass between reading and saving, so look once more.
			repeated = true
			continue
		case errors.Is(err, errUnfit):
			for _, o := range ops {
				switch o["kind"] {
				case "NextDay", "Start", "Finish", "Pause":
					return 0, clockProblem("The app does not trust this Mac's clock right now.")
				}
			}
			return 0, refused("The desk did not accept that edit.", "Check the desk with: pixel show")
		case err != nil:
			return 0, err
		}
		repeated = false
		if !more {
			return reply.Revision, nil
		}
	}
	return 0, refused("The desk kept changing while this edit was made.", "Try again in a moment.")
}

func clockProblem(message string) error {
	return &problem{exitClock, "clock_check", message, "A person needs to open the Mac app and answer Check clock."}
}
