package main

import (
	"context"
	"crypto/sha256"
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

// Keep the digest for comparisons even after the numbering table fills.
type label struct {
	text string
	key  [sha256.Size]byte
}

type labelSet map[[sha256.Size]byte]int

func (s *labelSet) other(raw []byte) label {
	key := sha256.Sum256(raw)
	n := (*s)[key]
	if n == 0 {
		if len(*s) >= 64 {
			return label{text: "other", key: key}
		}
		if *s == nil {
			*s = make(labelSet)
		}
		n = len(*s) + 1
		(*s)[key] = n
	}
	return label{text: "other" + strconv.Itoa(n), key: key}
}

type windowInfo struct {
	id, parent    x.Window
	x, y          int16
	width, height uint16
	mapped        byte
	override      bool
	class         label
	layer, name   string
	stack         int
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

type readerObserver struct {
	conn    *xgb.Conn
	classes labelSet
}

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
	cmd.SysProcAttr = getterAttrs()
	cmd.WaitDelay = 100 * time.Millisecond
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

func sleepState(state string) bool {
	switch state {
	case "screenSaver", "Screen Saver", "screensaver", "readyToSuspend", "suspended", "sleep", "suspend":
		return true
	}
	return false
}

func (s *labelSet) powerLabel(state string, err error) label {
	if err != nil || state == "" || state == "unknown" {
		return label{text: "unknown"}
	}
	// Preserve the spelling of recognized states. A fixture's "Screen Saver"
	// is not evidence that the reader reports "screenSaver".
	if state == "active" || state == "wakeup" || sleepState(state) {
		return label{text: state}
	}
	return s.other([]byte(state))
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
		action, w.id, w.parent, w.x, w.y, w.width, w.height, state, w.override, w.class.text, w.stack, w.layer, w.name)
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
	start := o.now()
	end := start.boot + int64(seconds)*1000
	stop := make(chan struct{})
	defer close(stop)
	go o.hardLimit(start.boot, end, stop)
	return o.observeUntil(src, start, end)
}

// Even the final line can block. The ticker only paces boot clock reads.
// Never wait for stdout, X, or a child on this path.
func (o *observer) hardLimit(start, end int64, stop <-chan struct{}) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	var forceAt int64
	for {
		select {
		case <-stop:
			return
		case <-tick.C:
			boot := o.now().boot
			// If the deadline passed in suspend, allow a normal poll to
			// print end= after resume. Another suspend counts toward grace.
			if boot >= end && forceAt == 0 {
				forceAt = boot + 750
			}
			if start < 0 || boot < start || (forceAt != 0 && boot >= forceAt) {
				os.Exit(1)
			}
		}
	}
}

func (o *observer) observeUntil(src observationSource, start stamp, end int64) error {
	reason, err := o.poll(src, start, end)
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

func (o *observer) poll(src observationSource, start stamp, end int64) (string, error) {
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
	var states labelSet
	var last label
	var asleep bool
	for {
		if reason, err := check(); reason != "" || err != nil {
			return reason, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(min(500, end-at.boot))*time.Millisecond)
		power := states.powerLabel(src.power(ctx))
		cancel()
		if reason, err := check(); reason != "" || err != nil {
			return reason, err
		}
		if power != last {
			if err := o.line(at, "power=%s", power.text); err != nil {
				return "", err
			}
			last = power
		}
		// The whole sleep may have fallen between two active readings.
		suspended := at.boot-start.boot-(at.active-start.active) > 100
		if suspended || sleepState(power.text) {
			asleep = true
		}
		woke := asleep && power.text == "active"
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
