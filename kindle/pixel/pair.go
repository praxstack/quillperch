package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// build.py fills this placeholder from mac/pair_reader.py.
//
//go:embed pair_reader.txt
var pairScript string
var pairLimit = 3 * time.Minute

func (x *tool) closeMac() error {
	if _, err := os.Lstat(x.client.path); os.IsNotExist(err) {
		return nil
	}
	if _, _, err := x.client.send("POST", "/close", nil, 5*time.Second); err != nil {
		var p *problem
		if errors.As(err, &p) && p.Code == "not_running" {
			// A crashed app left its socket file behind, or a busy one turned the
			// connection away. Only a running app holds the lock.
			if x.macRuns() {
				return refused("Quillperch is running but did not answer.", "Quit it from its menu, then try again.")
			}
			return nil
		}
		return err
	}
	// The private socket goes away only after the helper has stopped sync.
	for stop := time.Now().Add(15 * time.Second); time.Now().Before(stop); {
		if _, err := os.Lstat(x.client.path); os.IsNotExist(err) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return refused("The Mac desk could not confirm a safe close.", "")
}

func (x *tool) pair(k kindle, action string) (*answer, error) {
	if pairScript == "" {
		return nil, internal("Build pixel with kindle/pixel/build.py to include pairing.")
	}
	if !hasPython() {
		return nil, refused("Pairing over SSH needs Python 3.", "Pair with a code instead: pixel pair --code")
	}
	if _, err := k.run(closeReader); err != nil {
		return nil, err
	}
	err := x.closeMac()
	if err == nil {
		ctx, cancel := context.WithTimeout(context.Background(), pairLimit)
		defer cancel()
		args := []string{"-I", "-c", pairScript, action, k.Host, "--root", filepath.Dir(x.client.path), "--helper", macHelper()}
		cmd := exec.CommandContext(ctx, "python3", append(args, k.flags()...)...)
		// An interrupt, unlike a kill, lets the script remove the keys it made.
		cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
		cmd.WaitDelay = 90 * time.Second
		var why bytes.Buffer
		cmd.Stderr = &why
		if cmd.Run() != nil {
			message := strings.Join(strings.Fields(why.String()), " ")
			if message == "" || strings.HasPrefix(message, "Traceback") {
				message = "The pairing helper could not finish."
			}
			err = refused(message, "")
		}
	}
	// Attempt both restarts independently, even after a failed enrollment.
	x.quiet = true // starting the desk is enough
	_, macErr := cmdOpen(x, nil, nil)
	_, readerErr := k.run(openReader)
	for _, restart := range []error{macErr, readerErr} {
		if restart == nil {
			continue
		}
		var p *problem
		if err == nil {
			err = restart
		} else if errors.As(err, &p) {
			p.Hint = strings.TrimSpace(p.Hint + " " + restart.Error())
		}
	}
	if err != nil {
		return nil, err
	}
	return &answer{map[string]any{"paired": action == "pair"}, "The desks are " + action + "ed and open."}, nil
}

// hasPython looks without starting Apple's stand-in, which opens an offer to
// install the developer tools.
func hasPython() bool {
	path, err := exec.LookPath("python3")
	if err != nil {
		return false
	}
	return !mac || path != "/usr/bin/python3" || exec.Command("/usr/bin/xcode-select", "-p").Run() == nil
}

// macHelper is the desk of the app this tool came with, or of the installed app.
func macHelper() string {
	installed, name := "/Applications/Quillperch.app/Contents/MacOS/desk-server", "desk-server"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	var places []string
	if exe, err := os.Executable(); err == nil {
		if exe, err = filepath.EvalSymlinks(exe); err == nil {
			places = append(places, filepath.Join(filepath.Dir(exe), name))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && mac {
		places = append(places, filepath.Join(home, installed))
	}
	for _, path := range places {
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			return path
		}
	}
	if !mac && len(places) > 0 {
		return places[0]
	}
	return installed
}

// macRuns looks at the lock that the app holds as long as it runs.
func (x *tool) macRuns() bool {
	lock, err := os.Open(filepath.Join(filepath.Dir(x.client.path), "control.lock"))
	if err != nil {
		return !os.IsNotExist(err)
	}
	defer lock.Close()
	return lockTaken(lock)
}
