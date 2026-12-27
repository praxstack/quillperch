package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

var missedReading = errors.New("missing Kindle reading")
var unsafeDisplay = errors.New("The Kindle could not prepare the screen for the desk.")
var recoveryNeeded = errors.New("display cleanup uncertain; verify sleep override and browser geometry before relaunch")

func readerTarget() bool { return runtime.GOOS == "linux" && runtime.GOARCH == "arm" }

// Both the HTTP exit handler and the supervisor must observe the same result.
// Closing done publishes err even if one waiter arrived after the child exited.
type watchResult struct {
	done chan struct{}
	err  error
}

func startWatch(dir string, display *displayLease) (io.WriteCloser, *watchResult, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, nil, err
	}
	cmd := exec.Command(exe, "-display-child", dir)
	// Survive termination of the launcher's process group. The parent's only
	// write handle is close-on-exec. A killed server therefore delivers EOF.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Stderr = os.Stderr
	cmd.Stdout = display
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	if err = cmd.Start(); err != nil {
		in.Close()
		return nil, nil, err
	}
	result := &watchResult{done: make(chan struct{})}
	go func() { result.err = cmd.Wait(); close(result.done) }()
	return in, result, nil
}

type device interface {
	read(context.Context, string) (string, error)
	write(context.Context, string) error
	resize(context.Context, string) error
	sleep(context.Context) error
}
type reader struct{ panel string }

func command(parent context.Context, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(parent, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}
func (reader) read(ctx context.Context, property string) (string, error) {
	service := "com.lab126.powerd"
	if property == "activeApp" {
		service = "com.lab126.appmgrd"
	}
	return command(ctx, "lipc-get-prop", service, property)
}
func (reader) write(ctx context.Context, value string) error {
	_, err := command(ctx, "lipc-set-prop", "com.lab126.powerd", "preventScreenSaver", value)
	return err
}
func (reader) sleep(ctx context.Context) error {
	_, err := command(ctx, "lipc-set-prop", "com.lab126.powerd", "powerButton", "1")
	return err
}
func (reader) report(v byte) { os.Stdout.Write([]byte{v}) }

func (r reader) resize(ctx context.Context, action string) error {
	_, err := command(ctx, r.panel, action, "app")
	return err
}

func readerWatch(dir string) error {
	if !readerTarget() {
		return unsafeDisplay
	}
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return unsafeDisplay
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	panel := filepath.Join(filepath.Dir(exe), "panel")
	if info, err := os.Lstat(panel); err != nil || !info.Mode().IsRegular() {
		return unsafeDisplay
	}
	// A dying parent closes both pipes. Losing a report on stdout must
	// never kill this process before stdin EOF restores the override.
	signal.Ignore(syscall.SIGPIPE)
	return supervise(os.Stdin, reader{panel}, filepath.Join(dir, "display.pending"), lifetime, 10*time.Second, time.Second)
}

// The child alone changes power. Keep draining the parent pipe even during
// sleep so a server crash always cancels the hold.
type policy struct {
	idle        atomic.Bool
	transitions chan bool
	clock       func() (time.Time, int64)
}

func supervise(input io.Reader, d device, marker string, ttl, poll, retry time.Duration) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := &policy{transitions: make(chan bool)}
	first := make(chan struct{})
	pulses := make(chan time.Time)
	go func() {
		defer cancel()
		var b [1]byte
		for {
			if _, err := io.ReadFull(input, b[:]); err != nil || b[0] != 1 && b[0] != 2 {
				return
			}
			p.idle.Store(b[0] == 2)
			select {
			case pulses <- time.Now():
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() {
		defer cancel()
		var deadline time.Time
		var sleeping bool
		timer := time.NewTimer(ttl)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				return
			case sleeping = <-p.transitions:
				if sleeping {
					timer.Stop()
				} else {
					deadline = time.Now().Add(ttl)
					timer.Reset(ttl)
				}
			case stamp := <-pulses:
				if sleeping {
					continue
				}
				if deadline.IsZero() {
					close(first)
				} else if !stamp.Before(deadline) {
					return
				}
				deadline = stamp.Add(ttl)
				timer.Reset(time.Until(deadline))
			}
		}
	}()
	select {
	case <-ctx.Done():
		return unsafeDisplay
	case <-first:
	}
	err := hold(ctx, d, marker, poll, retry, p)
	if ctx.Err() != nil && errors.Is(err, unsafeDisplay) {
		return nil
	}
	return err
}

// The desk window is not a registered app, so the reader keeps reporting
// the Home screen it was opened from. Any other app has taken over.
func atHome(ctx context.Context, d device) error {
	for waits := 0; ; waits++ {
		app, err := d.read(ctx, "activeApp")
		if err != nil || app == "" {
			return missedReading
		}
		if app == "com.lab126.KPPMainApp" {
			return nil
		}
		if app != scriptLauncher || waits == 10 {
			return unsafeDisplay
		}
		select {
		case <-ctx.Done():
			return unsafeDisplay
		case <-time.After(launcherPause):
		}
	}
}

// A tap on a script tile, such as a second impatient tap on the desk's own,
// puts the Kindle's script launcher in front for a second or two even when
// the script ends at once. That is nobody using another app. Let it leave.
const scriptLauncher = "tech.hackerdude.shell_integration.launcher"

var launcherPause = 400 * time.Millisecond

func battery(ctx context.Context, d device) (int, error) {
	level, err := d.read(ctx, "battLevel")
	n, parse := strconv.Atoi(level)
	if err != nil || parse != nil || strconv.Itoa(n) != level || n < 0 || n > 100 {
		return 0, unsafeDisplay
	}
	return n, nil
}

func inspect(ctx context.Context, d device) (string, error) {
	for attempt := 0; attempt < 3 && ctx.Err() == nil; attempt++ {
		if err := atHome(ctx, d); err == missedReading {
			continue
		} else if err != nil {
			return "", err
		}
		if _, err := battery(ctx, d); err != nil {
			continue
		}
		flag, err := d.read(ctx, "preventScreenSaver")
		if err == nil && (flag == "0" || flag == "1") {
			return flag, nil
		}
	}
	return "", unsafeDisplay
}

// A full suspend and wake can fall between two looks at powerd.
func resumed(before, after int64, elapsed time.Duration) bool {
	return before > 0 && after-before-elapsed.Milliseconds() > 1000
}

var bootIDPath = "/proc/sys/kernel/random/boot_id"

var validBootID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func bootID() string {
	data, err := os.ReadFile(bootIDPath)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(data))
}

func displayNote(initial string) string {
	return "Check browser geometry and sleep state. Initial override " + initial + "\n"
}

// Only a confirmed restart releases a previous watchdog's claim.
func displayPending(marker string) bool {
	info, err := os.Lstat(marker)
	if err != nil {
		return !os.IsNotExist(err)
	}
	if !info.Mode().IsRegular() || info.Size() > 256 {
		return true
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return true
	}
	note := string(data)
	if note == "" {
		up := readerUptime()
		boot := time.Now().Add(-time.Duration(up) * time.Millisecond)
		if up <= 0 || !info.ModTime().Before(boot) {
			return true
		}
		return os.Remove(marker) != nil
	}
	saved, rest, _ := strings.Cut(note, "\n")
	current := bootID()
	if !validBootID.MatchString(saved) || !validBootID.MatchString(current) || saved == current ||
		(rest != displayNote("0") && rest != displayNote("1")) {
		return true
	}
	return os.Remove(marker) != nil
}

func hold(ctx context.Context, d device, marker string, poll, retry time.Duration, p *policy) (result error) {
	if ctx.Err() != nil {
		return nil
	}
	initial, err := inspect(ctx, d)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(marker, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return recoveryNeeded
	}
	// Until the first change below, a failure takes the marker away again.
	// A marker left with nothing changed refused every open until a restart.
	unchanged := func() error {
		_ = os.Remove(marker)
		return recoveryNeeded
	}
	_, err = f.WriteString(bootID() + "\n" + displayNote(initial))
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return unchanged()
	}
	dir, err := os.Open(filepath.Dir(marker))
	if err != nil {
		return unchanged()
	}
	defer dir.Close()
	if dir.Sync() != nil {
		return unchanged()
	}
	owned := false
	attempted := false
	defer func() {
		clean := context.Background()
		for i := 0; owned && i < 3; i++ {
			if i > 0 {
				time.Sleep(retry)
			}
			d.write(clean, "0")
			v, e := d.read(clean, "preventScreenSaver")
			if e == nil && v == "0" {
				owned = false
			}
		}
		leaveFailed := attempted && d.resize(clean, "leave") != nil
		if owned || leaveFailed || os.Remove(marker) != nil || dir.Sync() != nil {
			result = recoveryNeeded
		}
	}()
	if ctx.Err() != nil {
		return nil
	}
	attempted = true
	if d.resize(ctx, "enter") != nil {
		return unsafeDisplay
	}
	flag, err := inspect(ctx, d)
	if err != nil || flag != initial || ctx.Err() != nil {
		return unsafeDisplay
	}
	report := func(v byte) {
		if out, ok := d.(interface{ report(byte) }); ok {
			out.report(v)
		}
	}
	// Retry a lost readback on the next poll without repeating the write.
	pending := ""
	check := func() error {
		v, err := d.read(ctx, "preventScreenSaver")
		if err != nil || v != "0" && v != "1" {
			return missedReading
		}
		if pending != "" && v != pending || !owned && v != "0" {
			return unsafeDisplay
		}
		owned = v == "1"
		pending = ""
		return nil
	}
	set := func(want bool) error {
		if initial == "1" || want == owned {
			return nil
		}
		value := "0"
		if want {
			value = "1"
			owned = true
		} // A setter can apply and lose its reply.
		if d.write(ctx, value) != nil {
			return unsafeDisplay
		}
		pending = value
		return check()
	}
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	if p.clock == nil {
		p.clock = func() (time.Time, int64) { return time.Now(), readerUptime() }
	}
	sleeping, pressed, wasCharging := false, false, false
	misses := 0
	lastLevel := -1
	var awakeUntil, previous time.Time
	var uptime int64
	for look := 0; ; look++ {
		if misses >= 3 {
			return unsafeDisplay
		}
		if look > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-ticker.C:
			}
		}
		misses++
		state, e := d.read(ctx, "state")
		if e != nil || state == "" {
			if !sleeping && atHome(ctx, d) == unsafeDisplay {
				return unsafeDisplay
			}
			continue
		}
		asleep := state != "active"
		now, up := p.clock()
		woke := !asleep && (sleeping || resumed(uptime, up, now.Sub(previous)))
		previous, uptime = now, up
		if asleep != sleeping || woke {
			sleeping = asleep
			select {
			case p.transitions <- sleeping:
			case <-ctx.Done():
				return nil
			}
			if sleeping {
				report(screenAsleep)
			} else {
				// Ignore any idle pulse that was queued before the page saw wake.
				awakeUntil = now.Add(10 * time.Minute)
				pressed = false
				report(screenAwake)
			}
		}
		if !sleeping {
			if err := atHome(ctx, d); err != nil {
				if err == missedReading || woke {
					continue // Allow Home to return after the screen saver.
				}
				// Home may disappear between the two reads as the saver starts.
				if state, e := d.read(ctx, "state"); e == nil && state != "" && state != "active" {
					continue
				}
				return unsafeDisplay
			}
		}
		if pending != "" || !sleeping && initial == "0" && (look%6 == 0 || woke || misses > 1) {
			if err := check(); err == missedReading {
				continue
			} else if err != nil {
				return err
			}
		}
		if sleeping {
			if err := set(false); err == nil {
				misses = 0
			} else if err != missedReading {
				return err
			}
			continue
		}
		level, e := battery(ctx, d)
		if e != nil {
			continue
		}
		if lastLevel != level {
			report(byte(level))
			lastLevel = level
		}
		charging, e := d.read(ctx, "isCharging")
		if e != nil || charging != "0" && charging != "1" {
			continue
		}
		if wasCharging && charging == "0" {
			awakeUntil = now.Add(10 * time.Minute)
		}
		wasCharging = charging == "1"
		idle := p.idle.Load() && !now.Before(awakeUntil)
		want := charging == "1" || level > 15 && !idle
		if err := set(want); err == missedReading {
			continue
		} else if err != nil {
			return err
		}
		misses = 0
		if want {
			pressed = false
		}
		if initial == "0" && idle && !want && level > 15 && !pressed {
			// powerButton toggles. Recheck immediately and never repeat it while
			// waiting for a transition, even after a lost acknowledgement.
			if state, e := d.read(ctx, "state"); e == nil && state == "active" && ctx.Err() == nil && p.idle.Load() {
				pressed = true
				d.sleep(ctx)
			}
		}
	}
}
