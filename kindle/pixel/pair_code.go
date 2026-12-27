package main

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"
)

type pairReply struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	// Unpaired says that the code replaced an earlier pairing.
	Unpaired bool `json:"unpaired"`
	Seconds  int  `json:"seconds"`
	Codes    []struct {
		Digits  string `json:"digits"`
		Network string `json:"network"`
	} `json:"codes"`
}

func (x *tool) askPair(action, id string, replace bool) (pairReply, error) {
	var r pairReply
	return r, x.client.json("POST", "/pair", encode(map[string]any{"action": action, "id": id, "replace": replace}), 20*time.Second, &r)
}

// grouped writes a code the way the Mac window and the Kindle show it.
func grouped(digits string) string {
	var parts []string
	for ; len(digits) > 3; digits = digits[3:] {
		parts = append(parts, digits[:3])
	}
	return strings.Join(append(parts, digits), " ")
}

// cmdPair shows a code and waits. The app stops listening soon after this
// command stops asking, however it ends.
func cmdPair(x *tool, pos []string, opt map[string]string) (*answer, error) {
	const form = "Use: pixel pair --code [--replace]. To pair over SSH, use: pixel kindle pair"
	if _, code := opt["code"]; !code || len(pos) != 0 {
		return nil, usage(form)
	}
	if x.agent {
		return nil, usage("Ask the person to pair. They need to read the code and type it on the Kindle.")
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt)
	defer signal.Stop(stop)
	// The app unpairs only once it can show a code.
	_, replace := opt["replace"]
	r, err := x.askPair("start", "", replace)
	if err != nil {
		return nil, err
	}
	id := r.ID
	defer x.askPair("stop", id, false) // changes nothing once paired
	unpaired, now := r.Unpaired, " Nothing was changed."
	if unpaired {
		now = " This Mac is now unpaired. If your Kindle still shows a Mac, unpair it there too."
	}
	if x.json {
		writeJSON(x.out, map[string]any{"codes": r.Codes, "seconds": r.Seconds, "state": r.State, "unpaired": unpaired})
	} else {
		if unpaired {
			fmt.Fprintln(x.out, strings.TrimSpace(now))
		}
		for _, c := range r.Codes {
			if len(r.Codes) == 1 {
				fmt.Fprintln(x.out, "\n  "+grouped(c.Digits)+"\n")
			} else {
				fmt.Fprintln(x.out, "  "+grouped(c.Digits)+"   if the Kindle is on "+c.Network)
			}
		}
		fmt.Fprintln(x.out, r.Message)
		fmt.Fprintln(x.out, "The code works once, for 5 minutes. Press Control-C to stop.")
	}
	ended := func() error {
		switch {
		case r.Reason == "stopped":
			return refused("Pairing was stopped."+now, "")
		case unpaired:
			return refused(r.Message+now, "")
		}
		return refused(r.Message, "")
	}
	told := r.Message
	for {
		select {
		case <-stop:
			// The Kindle may have finished a moment ago.
			_, _ = x.askPair("stop", id, false)
			if r, err = x.askPair("status", id, false); err == nil && r.State == "paired" {
				return &answer{map[string]any{"paired": true, "state": r.State}, r.Message}, nil
			}
			if err == nil && r.State == "ended" {
				return nil, ended()
			}
			return nil, refused("Pairing was stopped."+now, "")
		case <-time.After(500 * time.Millisecond):
		}
		if r, err = x.askPair("status", id, false); err != nil {
			return nil, err
		}
		switch r.State {
		case "paired":
			return &answer{map[string]any{"paired": true, "state": r.State}, r.Message}, nil
		case "ended":
			return nil, ended()
		}
		if r.Message != told && !x.json {
			fmt.Fprintln(x.out, r.Message)
		}
		told = r.Message
	}
}
