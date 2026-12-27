package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os/exec"
	"time"

	"kindle-desk/panel/internal/store"
)

func validFeed(path string, data []byte, now int64) bool {
	var m fields
	if len(data) > 256<<10 || !store.ValidDocument(data) || !deskDecode(data, &m) {
		return false
	}
	var stamp, remaining, checked, until int64
	var rows [][]int64
	if path == "/v2/timer" {
		return m.exact("kind", "status", "asof", "remaining") && deskEnum(m["kind"], "focus", "break") &&
			deskEnum(m["status"], "running", "idle", "unavailable") &&
			deskDecode(m["asof"], &stamp) && stamp >= 0 && stamp <= now+5 && now-stamp < 40 &&
			deskDecode(m["remaining"], &remaining) && remaining >= 0 && remaining <= 172800 &&
			deskEnum(m["status"], "running") == (remaining > 0)
	}
	if path != "/v2/busy" || !deskDecode(m["checked"], &checked) || checked < 0 || checked > now+5 || now-checked > 360 || !deskDecode(m["intervals"], &rows) {
		return false
	}
	if deskEnum(m["status"], "unavailable") {
		return m.exact("status", "checked", "intervals") && len(rows) == 0
	}
	if !deskDecode(m["asof"], &stamp) || stamp > now+5 || stamp < 0 {
		return false
	}
	switch {
	case deskEnum(m["status"], "ok"):
		keys := []string{"status", "checked", "intervals", "source", "asof"}
		if end, ok := m["until"]; ok {
			// A local day may span a daylight-saving transition.
			if !deskDecode(end, &until) || until <= now || until > stamp+50*3600 {
				return false
			}
			keys = append(keys, "until")
		}
		if !m.exact(keys...) || !deskEnum(m["source"], "Mac Calendar") || now-stamp > 360 {
			return false
		}
	case deskEnum(m["status"], "snapshot"):
		if !m.exact("status", "checked", "intervals", "source", "asof", "until") || !deskEnum(m["source"], "Google Calendar") || !deskDecode(m["until"], &until) || until <= now || until > stamp+172800 {
			return false
		}
	default:
		return false
	}
	var previous int64
	for _, row := range rows {
		if len(row) != 2 || row[0] < previous || row[0] >= row[1] || row[1] >= 253402300800 || (until != 0 && row[1] > until) {
			return false
		}
		previous = row[1]
	}
	// Decoding JSON null into Go integer slices would otherwise silently yield zero.
	return !bytes.Contains(m["intervals"], []byte("null"))
}

// The adapter path is selected locally by the Mac operator. Only a closed
// enumeration of source names can cross the process boundary.
func feedAdapter(script string) func(context.Context, string) ([]byte, error) {
	return func(ctx context.Context, path string) ([]byte, error) {
		scope := "timer"
		if path == "/v2/busy" {
			scope = "busy"
		} else if path != "/v2/timer" {
			return nil, errPeer
		}
		cmd := exec.CommandContext(ctx, "python3", "-I", script, scope)
		cmd.WaitDelay = time.Second
		pipe, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			return nil, errPeer
		}
		raw, err := io.ReadAll(io.LimitReader(pipe, (256<<10)+1))
		pipe.Close()
		if cmd.Wait() != nil || err != nil || len(raw) > 256<<10 {
			return nil, errPeer
		}
		return raw, nil
	}
}

type sharingOptions struct {
	Backups  bool `json:"backups"`
	Calendar bool `json:"calendar"`
	Timer    bool `json:"timer"`
}

func (p *peer) clock(ctx context.Context, addr string) error {
	_, err := p.sharing(ctx, addr)
	return err
}

// Older receivers supply only a clock. Their read endpoints enforce access,
// but a sender must withhold records until backup acceptance is explicit.
func (p *peer) sharing(ctx context.Context, addr string) (*sharingOptions, error) {
	start := time.Now()
	raw, err := p.request(ctx, addr, "/v2/clock", nil)
	if err != nil {
		return nil, err
	}
	var m fields
	var stamp, offset int64
	if time.Since(start) > 5*time.Second || !store.ValidDocument(raw) || json.Unmarshal(raw, &m) != nil ||
		!deskDecode(m["epoch"], &stamp) || stamp < 0 || stamp < start.Unix()-5 || stamp > time.Now().Unix()+5 ||
		!deskDecode(m["offset"], &offset) || offset < -50400 || offset > 50400 {
		return nil, errPeer
	}
	if m.exact("epoch", "offset") {
		return nil, nil
	}
	var opts sharingOptions
	var sharing fields
	if !m.exact("epoch", "offset", "sharing") || !deskDecode(m["sharing"], &sharing) ||
		!sharing.exact("timer", "calendar", "backups") || !deskDecode(sharing["timer"], &opts.Timer) ||
		!deskDecode(sharing["calendar"], &opts.Calendar) || !deskDecode(sharing["backups"], &opts.Backups) {
		return nil, errPeer
	}
	return &opts, nil
}
