package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jezek/xgb"
	x "github.com/jezek/xgb/xproto"
)

func observeSeconds(args []string) int {
	if len(args) == 0 {
		return 60
	}
	n, err := strconv.Atoi(args[0])
	if len(args) != 1 || err != nil || n < 1 || n > 180 || strconv.Itoa(n) != args[0] {
		return 0
	}
	return n
}

type stamp struct{ boot, active int64 }

// Only the printable, filtered fields enter the comparison between polls.
type windowInfo struct {
	id, parent         x.Window
	x, y               int16
	width, height      uint16
	mapped             byte
	override           bool
	class, layer, name string
	stack              int
}

type observationSource interface {
	power(context.Context) (string, error)
	tree() ([]windowInfo, error)
}

type observer struct {
	now    func() stamp
	closed func() bool
	out    io.Writer
	period time.Duration
	lines  int
}

func observePanel(seconds int) error {
	// The library can log connection details. Print only our own fixed fields.
	xgb.Logger.SetOutput(io.Discard)
	signal.Ignore(syscall.SIGPIPE)
	o := observer{now: observeClock, closed: outputClosed, out: os.Stdout, period: 500 * time.Millisecond}
	return o.run(&readerObserver{}, seconds)
}

type readerObserver struct{ conn *xgb.Conn }

// Bound even a broken getter that streams output until its deadline.
type powerReply struct{ strings.Builder }

func (p *powerReply) Write(data []byte) (int, error) {
	if p.Len()+len(data) > 64 {
		return 0, io.ErrShortWrite
	}
	return p.Builder.Write(data)
}

func (*readerObserver) power(ctx context.Context) (string, error) {
	var out powerReply
	cmd := exec.CommandContext(ctx, "lipc-get-prop", "com.lab126.powerd", "state")
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func powerLabel(state string, err error) string {
	if err != nil || state == "" || state == "unknown" {
		return "unknown"
	}
	// Preserve the spelling of recognized states. A fixture's "Screen Saver"
	// is not evidence that the reader reports "screenSaver".
	switch state {
	case "active", "screenSaver", "Screen Saver", "screensaver", "readyToSuspend", "suspended", "sleep", "suspend", "wakeup":
		return state
	}
	// powerd words its own states. Show a new one if it is short and plain.
	for _, c := range []byte(state) {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ' ') {
			return "other"
		}
	}
	if len(state) > 24 {
		return "other"
	}
	return "other:" + state
}

const maxObserveLines = 2048

var lineLimit = errors.New("line-limit")

func (o *observer) line(at stamp, format string, args ...any) error {
	// Reserve the last line for the reason, even in a storm of X changes.
	if o.lines >= maxObserveLines-1 {
		return lineLimit
	}
	text := fmt.Sprintf(format, args...)
	_, err := fmt.Fprintf(o.out, "boot_ms=%d active_ms=%d %s\n", at.boot, at.active, text)
	o.lines++
	return err
}

func (o *observer) window(at stamp, action string, w windowInfo) error {
	state := "unknown"
	switch w.mapped {
	case x.MapStateUnmapped:
		state = "unmapped"
	case x.MapStateUnviewable:
		state = "unviewable"
	case x.MapStateViewable:
		state = "viewable"
	}
	return o.line(at, "window=%s id=%#x parent=%#x x=%d y=%d w=%d h=%d map=%s override=%t class=%s stack=%d layer=%s name=%s",
		action, w.id, w.parent, w.x, w.y, w.width, w.height, state, w.override, w.class, w.stack, w.layer, w.name)
}

func (o *observer) changes(at stamp, before, after []windowInfo) error {
	old := make(map[x.Window]windowInfo, len(before))
	for _, w := range before {
		old[w.id] = w
	}
	for _, w := range after {
		prev, ok := old[w.id]
		delete(old, w.id)
		if ok && w == prev {
			continue
		}
		action := "add"
		if ok {
			action = "change"
		}
		if err := o.window(at, action, w); err != nil {
			return err
		}
	}
	for _, w := range before {
		if _, gone := old[w.id]; gone {
			if err := o.window(at, "gone", w); err != nil {
				return err
			}
		}
	}
	return nil
}

func (o *observer) run(src observationSource, seconds int) error {
	reason, err := o.poll(src, seconds)
	if err == lineLimit {
		reason, err = "line-limit", nil
	}
	if reason == "" {
		return err // stdout has gone away
	}
	at := o.now()
	if _, e := fmt.Fprintf(o.out, "boot_ms=%d active_ms=%d end=%s\n", at.boot, at.active, reason); e != nil {
		return e
	}
	return err
}

func (o *observer) poll(src observationSource, seconds int) (string, error) {
	start := o.now()
	end := start.boot + int64(seconds)*1000
	// Either read can span a suspend. Check the boot clock again before
	// reporting a result or starting the next read.
	at := start
	check := func() (string, error) {
		if o.closed() {
			return "", io.ErrClosedPipe
		}
		at = o.now()
		if start.boot < 0 || start.active < 0 || at.boot < start.boot || at.active < start.active {
			return "clock-error", errors.New("missing clock")
		}
		if at.boot >= end {
			return "time-limit", nil
		}
		return "", nil
	}
	tick := time.NewTicker(o.period)
	defer tick.Stop()
	var previous []windowInfo
	var last string
	var asleep bool
	for {
		if reason, err := check(); reason != "" || err != nil {
			return reason, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(min(500, end-at.boot))*time.Millisecond)
		power := powerLabel(src.power(ctx))
		cancel()
		if reason, err := check(); reason != "" || err != nil {
			return reason, err
		}
		if power != last {
			if err := o.line(at, "power=%s", power); err != nil {
				return "", err
			}
			last = power
		}
		// The whole sleep may have fallen between two active readings.
		suspended := at.boot-start.boot-(at.active-start.active) > 100
		if suspended || (power != "unknown" && power != "active") {
			asleep = true
		}
		woke := asleep && power == "active"
		// A stalled X connection, even during setup, must not own the deadline.
		// Only one scan is outstanding. This command exits if it cannot finish.
		type scan struct {
			windows []windowInfo
			err     error
		}
		done := make(chan scan, 1)
		go func() {
			windows, err := src.tree()
			done <- scan{windows, err}
		}()
		var result scan
		select {
		case result = <-done:
		case <-time.After(time.Duration(min(1000, end-at.boot)) * time.Millisecond):
			if reason, err := check(); reason != "" || err != nil {
				return reason, err
			}
			return "x-timeout", errors.New("X did not answer")
		}
		if reason, err := check(); reason != "" || err != nil {
			return reason, err
		}
		if result.err != nil {
			return "x-error", result.err
		}
		if err := o.changes(at, previous, result.windows); err != nil {
			return "", err
		}
		previous = result.windows
		if woke {
			return "wake", nil
		}
		<-tick.C
	}
}
