package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// These run the copy a tap hands over to. distribution/test_usb.py taps the
// file itself, under a launcher that behaves like the Kindle's.
func TestMissingLauncherExplainsOnScreen(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	body, err := os.ReadFile("OfflineDesk.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "eips"), []byte("#!/bin/sh\necho \"$*\" >notice\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("/bin/sh", "-c", strings.NewReplacer("/mnt/us", dir+"/missing", "/tmp/pixel-", dir+"/pixel-").Replace(string(body)), "tile", "--tap")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir}
	if cmd.Run() == nil {
		t.Fatal("missing files")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "notice"))
	if !strings.Contains(string(b), "missing") {
		t.Fatal("no reason shown", string(b))
	}
}

func TestLaunchNotice(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	t.Setenv("PATH", dir)
	if err := os.WriteFile(filepath.Join(dir, "eips"), []byte("#!/bin/sh\necho \"$*\" >"+filepath.Join(dir, "notice")+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{busy, failed, missingFiles, bridgeFailed, windowFailed} {
		showFailure(err)
		b, e := os.ReadFile(filepath.Join(dir, "notice"))
		if e != nil || !strings.Contains(string(b), err.Error()) || strings.Count(string(b), ".") != 1 || len(b) > 60 {
			t.Fatal(err, string(b))
		}
	}
}

func TestLauncherCannotExecute(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	source, err := os.ReadFile("OfflineDesk.sh")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a complete USB package so the failure is in setsid itself.
	for name, script := range map[string]string{
		"setsid": "touch \"$HOME/called\"; exit 1", "eips": "echo \"$*\" >\"$HOME/notice\"",
		"flock": "exit 0", "uname": "echo armv7l", "mesquite": ":", "lua": ":",
		"lipc-set-prop": ":", "sha256sum": "exec shasum -a 256 \"$@\"",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	tile := strings.NewReplacer("/mnt/us", dir, "/tmp/pixel-", dir+"/pixel-",
		"/usr/bin/mesquite", dir+"/mesquite", "/usr/bin/lua", dir+"/lua",
		"/sys/class/graphics/fb0", dir).Replace(string(source))
	_, files, _ := strings.Cut(tile, "files=\"")
	files, _, _ = strings.Cut(files, "\"")
	setup := "echo 8 >bits_per_pixel; echo 600,800 >virtual_size; " +
		"echo 608 >stride; echo 0,0 >pan; echo U:600x800p-0 >mode; mkdir -p documents pixel-offline/app\n" +
		"files=\"" + files + "\"\ntouch $files; sha256sum $files >SHA256SUMS || exit 1\n"
	cmd := exec.Command("/bin/sh", "-c", setup+tile+"\nwait\n", "tile", "--tap")
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "HOME=" + dir}
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "notice"))
	if _, err := os.Stat(filepath.Join(dir, "called")); err != nil || !strings.Contains(string(b), "could not start") {
		t.Fatal("silent startup failure", string(b))
	}
}

func fakeHome(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "lipc-get-prop"), []byte(`#!/bin/sh
[ "$1 $2" != "com.lab126.powerd state" ] || { echo active; exit; }
[ "$1 $2" = "com.lab126.appmgrd activeApp" ] || exit 1
echo "${FRONT-com.lab126.KPPMainApp}"
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FRONT", "com.lab126.KPPMainApp")
}

func TestNeverPaintOverABook(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	t.Setenv("PATH", dir)
	source, err := os.ReadFile("OfflineDesk.sh")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "notice")
	if err = os.WriteFile(filepath.Join(dir, "eips"), []byte("#!/bin/sh\n: >"+path+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"book", ""} {
		t.Setenv("FRONT", app)
		showFailure(failed)
		cmd := exec.Command("/bin/sh", "-c", strings.NewReplacer("/mnt/us", dir+"/missing", "/tmp/pixel-", dir+"/pixel-").Replace(string(source)), "tile", "--tap")
		if cmd.Run() == nil {
			t.Fatal("missing launcher succeeded")
		}
		if _, err = os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("painted over", app)
		}
	}
}

func TestHelperFailureNoticeFitsReopen(t *testing.T) {
	// Leave room in the 15 second grace period for checking Home and
	// stopping the window, each of which can take two seconds.
	if noticeTime < 8*time.Second || noticeTime+4*time.Second >= 15*time.Second {
		t.Fatalf("unexpected notice duration %v", noticeTime)
	}
}

func TestHelperExitAfterOpeningIsSilent(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	t.Setenv("FRONT", "book")
	t.Setenv("PATH", dir)
	oldRunner, oldTime := runnerPath, noticeTime
	defer func() { runnerPath, noticeTime = oldRunner, oldTime }()
	runnerPath = filepath.Join(dir, "runner")
	noticeTime = time.Millisecond
	for name, body := range map[string]string{
		"pilot": "echo http://127.0.0.1:8788/#" + strings.Repeat("a", 48) + "\nexit 1",
		"panel": "exit 0", "runner": "exec /bin/sleep 5", "lipc-set-prop": "exit 0", "lua": "read url",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := launch(context.Background(), dir, filepath.Join(dir, "lock"), filepath.Join(dir, "lua")); err != nil {
		t.Fatal(err)
	}
}

// The window can fail to jump to the desk page. The desk then closed after half
// a minute with no message at all.
func TestAPageThatNeverOpensIsReported(t *testing.T) {
	dir := t.TempDir()
	fakeHome(t, dir)
	t.Setenv("PATH", dir)
	oldRunner, oldTime := runnerPath, noticeTime
	defer func() { runnerPath, noticeTime = oldRunner, oldTime }()
	runnerPath, noticeTime = filepath.Join(dir, "runner"), time.Millisecond
	for name, body := range map[string]string{
		"pilot": "echo http://127.0.0.1:8788/#" + strings.Repeat("a", 48) + "\nexit 21",
		"panel": "exit 0", "runner": "exec /bin/sleep 5", "lipc-set-prop": "exit 0", "lua": "read url",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := launch(context.Background(), dir, filepath.Join(dir, "lock"), filepath.Join(dir, "lua")); err != bridgeFailed {
		t.Fatal(err)
	}
}

// The window's program takes a second to start, so it starts with the helper.
// It shows nothing until the helper has answered: a notice needs a clear screen.
func TestTheWindowStartsBesideTheHelper(t *testing.T) {
	for _, c := range []struct {
		pilot string
		want  error
		order string
	}{
		{"while [ ! -e $D/runner ]; do sleep 0.05; done; echo ready >>$D/order; echo http://127.0.0.1:8788/#" + strings.Repeat("a", 48) + "; exit 0", nil, "ready load"},
		{"while [ ! -e $D/runner ]; do sleep 0.05; done; echo ready >>$D/order; exit 1", failed, "ready"},
	} {
		dir := t.TempDir()
		fakeHome(t, dir)
		t.Setenv("PATH", dir+":/usr/bin:/bin")
		t.Setenv("D", dir)
		old := runnerPath
		defer func() { runnerPath = old }()
		runnerPath = filepath.Join(dir, "runner-program")
		for name, body := range map[string]string{
			"pilot": c.pilot, "panel": "exit 0", "lipc-set-prop": "echo load >>$D/order", "lua": "read url",
			"runner-program": "echo $$ >$D/runner; exec sleep 5",
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		if err := launch(ctx, dir, filepath.Join(dir, "lock"), filepath.Join(dir, "lua")); err != c.want {
			t.Fatal(err)
		}
		order, _ := os.ReadFile(filepath.Join(dir, "order"))
		if got := strings.Join(strings.Fields(string(order)), " "); got != c.order {
			t.Fatal(got)
		}
		pid, _ := os.ReadFile(filepath.Join(dir, "runner"))
		if n, err := strconv.Atoi(strings.TrimSpace(string(pid))); err != nil || syscall.Kill(n, 0) == nil {
			t.Fatal("the window's program was left running", err)
		}
	}
}

func withTileLock(t *testing.T) string {
	t.Helper()
	if os.Getenv("LOCK_CHILD") == "" {
		dir := t.TempDir()
		lock, err := os.Create(filepath.Join(dir, "tile"))
		if err != nil {
			t.Fatal(err)
		}
		defer lock.Close()
		if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			t.Fatal(err)
		}
		// A file handed over as the seventh extra one becomes number 9.
		cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
		cmd.Env = append(os.Environ(), "LOCK_CHILD="+dir)
		cmd.ExtraFiles = []*os.File{lock, lock, lock, lock, lock, lock, lock}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		return ""
	}
	return os.Getenv("LOCK_CHILD")
}

// The tile's lock is file 9. The helper shares it. The window and the keyboard
// can outlive the launcher, so they must not hold it.
func TestOnlyTheHelperHoldsTheTileLock(t *testing.T) {
	dir := withTileLock(t)
	if dir == "" {
		return
	}
	fakeHome(t, dir)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	t.Setenv("D", dir)
	runnerPath = filepath.Join(dir, "runner-program")
	held := "if ( : >&9 ) 2>/dev/null; then echo held >$D/%s; else echo free >$D/%s; fi; "
	for name, body := range map[string]string{
		"pilot": strings.ReplaceAll(held, "%s", "helper") + "while [ ! -e $D/window ]; do sleep 0.05; done; echo http://127.0.0.1:8788/#" + strings.Repeat("a", 48) + "; while [ ! -s $D/panel-said ]; do sleep 0.05; done; exit 0",
		"panel": "[ \"$1\" = check ] && exit 0; " + strings.ReplaceAll(held, "%s", "panel-said"), "lipc-set-prop": strings.ReplaceAll(held, "%s", "keys"), "lua": "read url",
		"runner-program": strings.ReplaceAll(held, "%s", "window") + "exec sleep 5",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if err := launch(ctx, dir, filepath.Join(dir, "lock"), filepath.Join(dir, "lua")); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"helper": "held", "window": "free", "keys": "free", "panel-said": "free"} {
		if got, _ := os.ReadFile(filepath.Join(dir, name)); strings.TrimSpace(string(got)) != want {
			t.Errorf("%s: %q, want %s", name, got, want)
		}
	}
}

func TestReaderRelaunch(t *testing.T) {
	dir := withTileLock(t)
	if dir == "" {
		return
	}
	script := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	t.Setenv("PIXEL_USB", dir)
	old := runnerPath
	defer func() { runnerPath = old }()
	runnerPath = script("runner", "exec sleep 15")
	script("lipc-set-prop", ":")
	script("panel", ":")
	lua := script("lua", "cat >>opened")
	script("pilot", `echo "http://127.0.0.1:8788/#`+strings.Repeat("a", 48)+`"
if [ ! -e first ]; then touch first; exit 20; fi
echo second >&9
exit 0`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := runReader(ctx, dir, filepath.Join(dir, "lock"), lua); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "opened"))
	if err != nil || strings.Count(string(data), "http://") != 2 {
		t.Fatalf("launches %q: %v", data, err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "tile")); string(got) != "second\n" {
		t.Fatal("second pilot did not inherit the tile lock on fd 9")
	}
	for _, folder := range []string{"pixel-data", "pixel-offline"} {
		if err := os.MkdirAll(filepath.Join(dir, folder, "desk"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := runReader(ctx, dir, filepath.Join(dir, "lock"), lua); err != nil {
		t.Fatal("two desks must reach the recovery helper", err)
	}
}
