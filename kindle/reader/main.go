// Command reader owns the lifetime of a supervised offline pilot.
// Build separately for the isolated reader experiment. No automatic install.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

//go:embed open.lua
var bridge string

// The system app runner shows local pages in its own window. The reader's web
// browser refuses every loopback address.
const appID = "org.pixelcompanion.desk"

var grant = regexp.MustCompile("^http://127[.]0[.]0[.]1:8788/#[a-f0-9]{48}$")

// The menu script shows its own notice only when this program could not.
const noticeShown = 3

var failed = errors.New("The desk helper did not respond.")
var busy = errors.New("There is another display session open.")
var missingFiles = errors.New("Some desk files are missing.")
var windowFailed = errors.New("The Kindle could not open the desk window.")
var bridgeFailed = errors.New("The desk page could not load.")

func homeInFront() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	app, err := exec.CommandContext(ctx, "lipc-get-prop", "com.lab126.appmgrd", "activeApp").Output()
	return err == nil && strings.TrimSpace(string(app)) == "com.lab126.KPPMainApp"
}

func showFailure(reason error) bool {
	if !homeInFront() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "eips", "1", "4", reason.Error()).Run() == nil
}

var restart = errors.New("start desk")
var runnerPath = "/usr/bin/mesquite"

// Present only after pairing with a Mac. The helper checks who owns it.
const syncHome = "/var/local/pixel-companion"

var noticeTime = 8 * time.Second

// The display lock proves no other launcher is alive. Any runner still showing
// this app was left behind by a launcher that was killed.
func clearAbandoned() {
	paths, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	for _, path := range paths {
		line, err := os.ReadFile(path)
		if err != nil || !strings.HasPrefix(string(line), runnerPath+"\x00-l\x00"+appID+"\x00") {
			continue
		}
		if pid, err := strconv.Atoi(filepath.Base(filepath.Dir(path))); err == nil {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

type window struct {
	cmd  *exec.Cmd
	done chan struct{}
}

// The pilot shares the tile lock. The window and keyboard can outlive us, so
// they must not hold it.
func keepLock(share bool) {
	flag := syscall.FD_CLOEXEC
	if share {
		flag = 0
	}
	syscall.Syscall(syscall.SYS_FCNTL, 9, syscall.F_SETFD, uintptr(flag))
}

// The runner takes a second to start. It shows nothing before load.
func startWindow(dir string) (*window, error) {
	clearAbandoned()
	cmd := exec.Command(runnerPath, "-l", appID, "-c", "file://"+filepath.Join(dir, "app")+"/")
	cmd.Env = append(os.Environ(), "DISPLAY=:0")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return nil, windowFailed
	}
	w := &window{cmd, make(chan struct{})}
	go func() { cmd.Wait(); close(w.done) }()
	return w, nil
}

func (w *window) load(ctx context.Context) error {
	// The runner takes a moment to join the message bus. The Lua module cannot
	// report a missing service, so confirm the load step with the system tool.
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		if exec.CommandContext(ctx, "lipc-set-prop", appID, "load", "1:app://"+appID).Run() == nil {
			return nil
		}
		select {
		case <-w.done:
			return windowFailed
		case <-ctx.Done():
			return windowFailed
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (w *window) close() {
	syscall.Kill(-w.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-w.done:
	case <-time.After(2 * time.Second):
		syscall.Kill(-w.cmd.Process.Pid, syscall.SIGKILL)
		<-w.done
	}
}

func launch(ctx context.Context, dir, lockPath, lua string) error {
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return busy
	}
	defer lock.Close()
	if info, e := lock.Stat(); e != nil || !info.Mode().IsRegular() || syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return busy
	}
	for _, name := range []string{"pilot", "panel"} {
		if info, e := os.Lstat(filepath.Join(dir, name)); e != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			return missingFiles
		}
	}
	if exec.CommandContext(ctx, filepath.Join(dir, "panel"), "check").Run() != nil {
		return errors.New("Cannot confirm a supported grey screen and window size.")
	}
	desk := filepath.Join(dir, "desk")
	if root := os.Getenv("PIXEL_USB"); root != "" {
		desk = filepath.Join(root, "pixel-data", "desk")
		old := filepath.Join(root, "pixel-offline", "desk")
		if _, err := os.Lstat(old); !os.IsNotExist(err) {
			// The helper checks both locations before opening either store.
			desk = old
		}
	}
	args := []string{"-supervised", "-display-watch", "-recovery-ui", "-store", desk}
	if info, e := os.Lstat(filepath.Join(syncHome, "peer.pem")); e == nil && info.Mode().IsRegular() {
		args = append(args, "-sync-home", syncHome)
	}
	child := exec.Command(filepath.Join(dir, "pilot"), args...)
	child.Dir = dir
	child.Stderr = os.Stderr
	input, err := child.StdinPipe()
	if err != nil {
		return failed
	}
	defer input.Close()
	output, err := child.StdoutPipe()
	if err != nil {
		return failed
	}
	defer output.Close()
	keepLock(false)
	view, err := startWindow(dir)
	if err != nil {
		return err
	}
	defer view.close()
	keepLock(true)
	err = child.Start()
	keepLock(false)
	if err != nil {
		return failed
	}
	// Keep the private control pipe open until the window closes. Killing this
	// process also closes it. No URL or grant is ever written to a file.
	ready := make(chan string, 1)
	go func() {
		line, e := bufio.NewReaderSize(output, 128).ReadSlice('\n')
		if e != nil {
			ready <- ""
			return
		}
		ready <- string(line[:len(line)-1])
	}()
	stop := func() {
		input.Close()
		// Startup failure can include a blocked filesystem lock. Bound that wait.
		timer := time.AfterFunc(25*time.Second, func() { child.Process.Kill() })
		child.Wait()
		timer.Stop()
	}
	var address string
	select {
	case address = <-ready:
	case <-ctx.Done():
		stop()
		return ctx.Err()
	case <-time.After(8 * time.Second):
		stop()
		return failed
	}
	if !grant.MatchString(address) || ctx.Err() != nil {
		stop()
		return failed
	}
	if err := view.load(ctx); err != nil {
		stop()
		return err
	}
	keys := exec.Command(filepath.Join(dir, "panel"), "keyboard")
	keys.Stderr = os.Stderr
	if keys.Start() == nil {
		defer func() { keys.Process.Kill(); keys.Wait() }()
	}
	deadline, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	opener := exec.CommandContext(deadline, lua, "-e", "\n"+bridge)
	opener.Dir = dir
	opener.Stdin = strings.NewReader(address + "\n")
	// No diagnostics from the platform bridge can disclose the URL.
	if opener.Run() != nil {
		stop()
		return bridgeFailed
	}
	finished := make(chan error, 1)
	go func() { finished <- child.Wait() }()
	select {
	case err = <-finished:
	case <-ctx.Done():
		input.Close()
		err = <-finished
	case <-view.done:
		input.Close()
		<-finished
		return nil
	}
	if err != nil && child.ProcessState.ExitCode() == 20 && ctx.Err() == nil {
		return restart
	}
	if err != nil && child.ProcessState.ExitCode() == 21 && ctx.Err() == nil {
		return bridgeFailed // the window never reached the page
	}
	// After the handoff the page owns notices. A book may already be open.
	if err != nil && homeInFront() {
		// The page is explaining what to check. Leave time to read it.
		select {
		case <-time.After(noticeTime):
		case <-ctx.Done():
		case <-view.done:
		}
	}
	return nil
}
func main() {
	if runtime.GOOS != "linux" || runtime.GOARCH != "arm" || len(os.Args) != 1 {
		fmt.Fprintln(os.Stderr, "This launcher requires a configured ARM reader.")
		os.Exit(2)
	}
	exe, err := os.Executable()
	if err != nil {
		if showFailure(missingFiles) {
			os.Exit(noticeShown)
		}
		os.Exit(1)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGHUP, syscall.SIGTERM)
	defer cancel()
	if err = runReader(ctx, filepath.Dir(exe), "/tmp/pixel-desk.lock", "/usr/bin/lua"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		if ctx.Err() != nil {
			return
		}
		if showFailure(err) {
			os.Exit(noticeShown)
		}
		os.Exit(1)
	}
}

func runReader(ctx context.Context, dir, lockPath, lua string) error {
	err := launch(ctx, dir, lockPath, lua)
	if err == restart {
		return launch(ctx, dir, lockPath, lua)
	}
	return err
}
