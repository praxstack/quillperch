package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Run the actual remote programs against a private directory. Replace only
// the hardware, process control and pairing commands.
func TestSetupAndUninstall(t *testing.T) {
	f := fakeKindle(t)
	oldTar, oldPair := readerTar, pairScript
	defer func() { readerTar, pairScript = oldTar, oldPair }()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	var sums string
	for _, name := range []string{"documents/OfflineDesk.sh", "pixel-offline/pilot", "SHA256SUMS"} {
		data := "program"
		if name == "SHA256SUMS" {
			data = sums
		}
		sums += fmt.Sprintf("%x  %s\n", sha256.Sum256([]byte(data)), name)
		tw.WriteHeader(&tar.Header{Name: name, Mode: 0700, Size: int64(len(data))})
		tw.Write([]byte(data))
	}
	tw.Close()
	readerTar = b.Bytes()
	pairScript = `
import os,sys,pathlib
p=pathlib.Path(os.environ["HOME"])/"paired"
assert sys.argv[1]==("addresses" if p.exists() else "pair")
if os.getenv("FAIL")=="pair":sys.exit(1)
p.touch()
`
	write := func(name, data string) {
		path := filepath.Join(f.dir, name)
		os.MkdirAll(filepath.Dir(path), 0700)
		if err := os.WriteFile(path, []byte(data), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("ssh", `#!/bin/sh
for script do :; done
cd "$HOME" || exit 1
case "$script" in
 true) step=find;;
 *'kill -TERM'*|*'# pixel idle'*) step=close;;
 *'ready()'*) step=open;;
 *'# pixel check'*) step=check;;
 *'# pixel backup'*) step=backup;;
 *'# pixel install'*) step=install;;
 *'# pixel uninstall'*) step=uninstall;;
 *'# pixel delete'*) step=delete;;
 *'# pixel doctor'*) [ ! -f broken ] || { echo '{"error":"copy"}'; exit 0; }
  [ ! -f silent ] || exit 1
  echo '{"version":"'"$(cat installed 2>/dev/null || echo 0.2.3)"'","firmware":"5.18.1.1.1","battery":71,"paired":true,"free":456,"lastSync":123,"error":"private@home","name":"private"}';exit 0;;
 *'# pixel package'*) script=$(printf '%s' "$script" | sed 's|/mnt/us|us|g'); exec sh -c "$script";;
 *) exit 1;;
esac
echo "$step" >>steps
[ "$step" != "$FAIL" ] || exit 1
case "$step" in
 find|close|open) exit 0;;
 check) [ ! -f paired ] || echo paired;exit 0;;
esac
script=$(printf '%s' "$script" | sed 's|/mnt/us|us|g;s|/tmp/pixel-tile.lock|tile.lock|g;s|/proc/|proc/|g;s|/var/local/pixel-companion|pair|g')
exec sh -c "$script"
`)
	write("sha256sum", "#!/bin/sh\nexec shasum -a 256 \"$@\"\n")
	write("flock", "#!/bin/sh\nexit 0\n")
	write("us/pixel-offline/desk/state.A", "saved text")
	write("us/pixel-install.abc123/partial", "partial")
	write("sync", "#!/bin/sh\nfor dir in pixel-install.??????; do [ ! -f \"$dir/SHA256SUMS\" ] || touch \"$dir/synced\"; done\nexit 0\n")
	write("mv", `#!/bin/sh
case "$2" in pixel-install.*/*) [ -f "${2%%/*}/synced" ] || exit 1;; esac
exec /bin/mv "$@"
`)
	write("us/documents/book", "book")
	write("us/pixel-versions/keep.txt", "saved words")
	check := func() {
		t.Helper()
		data, _ := os.ReadFile(filepath.Join(f.dir, "us/pixel-offline/desk/state.A"))
		if string(data) != "saved text" {
			t.Fatal("lost desk")
		}
	}
	var s *http.Server
	defer func() {
		if s != nil {
			s.Close()
		}
	}()
	run := func(input string, args ...string) int {
		x := tool{in: strings.NewReader(input), out: &bytes.Buffer{}, launch: func() error {
			if os.Getenv("FAIL") == "mac" {
				return os.ErrPermission
			}
			ln, err := net.Listen("unix", f.socket)
			if err != nil {
				return err
			}
			mux := http.NewServeMux()
			mux.HandleFunc("POST /close", func(w http.ResponseWriter, r *http.Request) { ln.Close(); w.WriteHeader(204) })
			mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, `{"version":"1"}`) })
			s = &http.Server{Handler: mux}
			go s.Serve(ln)
			return nil
		}}
		var bad bytes.Buffer
		code := x.main(append([]string{"--socket", f.socket}, args...), &bad)
		if code != 0 && os.Getenv("FAIL") == "" {
			t.Log(bad.String())
		}
		return code
	}
	if run("", "setup", "--dry-run") != 0 {
		t.Fatal("plan")
	}
	for _, path := range []string{"kindle.json", "us/documents/OfflineDesk.sh", "paired"} {
		if _, err := os.Stat(filepath.Join(f.dir, path)); !os.IsNotExist(err) {
			t.Fatal("changed", path)
		}
	}
	for _, step := range []string{"find", "check", "close", "backup", "install", "pair", "mac", "open", "", ""} {
		t.Setenv("FAIL", step)
		if step == "" {
			write("us/pixel-versions/back", "old")
		}
		if (run("", "setup") == 0) != (step == "") {
			t.Fatal("setup", step)
		}
		check()
	}
	if _, err := os.Stat(f.dir + "/us/pixel-install.abc123"); !os.IsNotExist(err) {
		t.Fatal("setup left partial install")
	}
	backups, _ := filepath.Glob(filepath.Join(f.dir, "us/pixel-backups/*/pixel-offline/desk/state.A"))
	if len(backups) == 0 {
		t.Fatal("no backup")
	}
	if data, _ := os.ReadFile(backups[0]); string(data) != "saved text" {
		t.Fatal("bad backup")
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "us/pixel-offline/pilot")); string(data) != "program" {
		t.Fatal("install")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "us/pixel-versions/back")); !os.IsNotExist(err) {
		t.Error("setup kept the rollback")
	}
	report := f.ok("doctor")
	if strings.Contains(fmt.Sprint(report), "private") || report["firmware"] != "5.18.1.1.1" || report["battery"] != 71.0 || report["lastSync"] != 123.0 {
		t.Fatal(report)
	}
	// A trial build calls itself by the same version. Its files give it away.
	if report["shipped"] != true || report["note"] != nil {
		t.Fatal("setup's own build was not recognised:", report)
	}
	sumsPath := filepath.Join(f.dir, "us/SHA256SUMS")
	installedSums, _ := os.ReadFile(sumsPath)
	write("us/SHA256SUMS", string(installedSums)+"\n")
	if report = f.ok("doctor"); report["shipped"] != false || !strings.Contains(fmt.Sprint(report["note"]), "did not ship") {
		t.Fatal("a build from elsewhere was not named:", report)
	}
	write("us/SHA256SUMS", string(installedSums))
	// An older copy of pixel must not put its build over a newer Kindle, and
	// the dry run has to show what is there and what would be installed.
	write("installed", "99.0.0")
	os.Remove(filepath.Join(f.dir, "steps"))
	plan := f.ok("setup", "--dry-run")
	if plan["installed"] != "99.0.0" || plan["installs"] != version || !strings.Contains(fmt.Sprint(plan["plan"]), "older") {
		t.Fatal(plan)
	}
	if run("", "setup") != exitRefused {
		t.Fatal("an older build was installed over a newer one")
	}
	if steps, _ := os.ReadFile(filepath.Join(f.dir, "steps")); strings.Contains(string(steps), "backup") || strings.Contains(string(steps), "install") || strings.Contains(string(steps), "close") {
		t.Fatal("the Kindle was changed before the refusal:", string(steps))
	}
	if run("", "setup", "--downgrade") != 0 {
		t.Fatal("the person could not choose the older build")
	}
	os.Remove(filepath.Join(f.dir, "installed"))
	if plan = f.ok("setup", "--dry-run"); plan["installed"] != "0.2.3" || strings.Contains(fmt.Sprint(plan["plan"]), "older") {
		t.Fatal(plan)
	}
	// Missing Kindle files are a failure for a script that checks the exit code.
	write("broken", "")
	f.fails(exitRefused, "doctor")
	if plan = f.ok("setup", "--dry-run"); plan["installed"] != "" {
		t.Fatal(plan)
	}
	os.Remove(filepath.Join(f.dir, "broken"))
	// A Kindle that does not answer may hold a newer build. Setup does not
	// guess: it refuses, says why, and --downgrade still installs.
	write("silent", "")
	os.Remove(filepath.Join(f.dir, "steps"))
	if r := f.fails(exitRefused, "setup"); !strings.Contains(fmt.Sprint(r), "could not be read") {
		t.Fatal(r)
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "steps")); strings.Contains(string(data), "install") || strings.Contains(string(data), "backup") {
		t.Fatalf("installed without knowing what was there: %s", data)
	}
	if plan = f.ok("setup", "--dry-run"); !strings.Contains(fmt.Sprint(plan["plan"]), "could not be read") {
		t.Fatal(plan)
	}
	os.Remove(filepath.Join(f.dir, "silent"))
	for _, step := range []string{"find", "close", "uninstall", ""} {
		t.Setenv("FAIL", step)
		if (run("", "uninstall") == 0) != (step == "") {
			t.Fatal("uninstall", step)
		}
		check()
	}
	if _, err := os.Stat(filepath.Join(f.dir, "us/documents/OfflineDesk.sh")); !os.IsNotExist(err) {
		t.Fatal("tile remains")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "us/SHA256SUMS")); !os.IsNotExist(err) {
		t.Fatal("manifest remains")
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "us/pixel-versions/keep.txt")); string(data) != "saved words" {
		t.Fatal("removed unrelated work")
	}
	if run("no\n", "uninstall", "--delete-desk") == 0 {
		t.Fatal("no confirmation")
	}
	check()
	t.Setenv("FAIL", "delete")
	if run("DELETE\n", "uninstall", "--delete-desk") == 0 {
		t.Fatal("ignored failure")
	}
	check()
	t.Setenv("FAIL", "")
	if run("DELETE\n", "uninstall", "--delete-desk") != 0 {
		t.Fatal("delete")
	}
	if _, err := os.Stat(filepath.Join(f.dir, "us/pixel-offline/desk")); !os.IsNotExist(err) {
		t.Fatal("desk remains")
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "us/pixel-desk.fresh")); string(data) != "Pixel Companion\n" {
		t.Error("no fresh start after confirmed delete")
	}
	if data, _ := os.ReadFile(filepath.Join(f.dir, "us/documents/book")); string(data) != "book" {
		t.Fatal("removed book")
	}
}

// Execute only against a private volume and process tree.
func deviceScript(t *testing.T, root, script string) int {
	t.Helper()
	script = strings.NewReplacer("/mnt/us", root+"/us", "/proc/", root+"/proc/", "/tmp/pixel-tile.lock", root+"/tile.lock", "/var/local/pixel-companion", root+"/pair").Replace(script)
	cmd := exec.Command("sh", "-c", script)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"))
	data, err := cmd.CombinedOutput()
	if err != nil {
		t.Log(string(data), err)
	}
	return cmd.ProcessState.ExitCode()
}

func TestSetupBusy(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/proc/123", 0700)
	os.MkdirAll(root+"/us/pixel-data/desk", 0700)
	os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
	for _, base := range []string{"/tmp/pixel-run.abc123", "/var/tmp/pixel-run.abc123", "/mnt/us"} {
		for _, name := range []string{"reader", "pilot"} {
			os.WriteFile(root+"/proc/123/status", []byte("Name:\t"+name+"\n"), 0600)
			os.Remove(root + "/proc/123/exe")
			os.Symlink(strings.Replace(base, "/mnt/us", root+"/us", 1)+"/pixel-offline/"+name, root+"/proc/123/exe")
			if name == "reader" && deviceScript(t, root, readerChecks+`[ -n "$reader" ]`) != 0 {
				t.Errorf("missed %s", base)
			}
			for action, script := range map[string]string{"backup": backupDevice, "install": installDevice, "uninstall": uninstallDevice, "delete": deleteDesk} {
				if code := deviceScript(t, root, script); code != 15 {
					t.Errorf("%s %s %s returned %d", action, base, name, code)
				}
			}
		}
	}
	if _, err := os.Stat(root + "/us/pixel-data/desk"); err != nil {
		t.Fatal("desk removed while busy")
	}
}

func TestBackupFailure(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/us/pixel-offline/desk", 0700)
	os.WriteFile(root+"/us/pixel-offline/desk/note", []byte("saved"), 0600)
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(root+"/"+name, []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("flock", "exit 0")
	write("df", "echo header; echo 'disk 100000 100000 0 100% /mnt/us'")
	if code := deviceScript(t, root, backupDevice); code != 19 {
		t.Errorf("no space returned %d", code)
	}
	if _, err := os.Stat(root + "/us/pixel-backups"); !os.IsNotExist(err) {
		t.Error("wrote before checking space")
	}
	os.Remove(root + "/df")
	if deviceScript(t, root, backupDevice) != 0 {
		t.Fatal("backup failed")
	}
	backups := root + "/us/pixel-backups/"
	files, _ := filepath.Glob(backups + "save.*/pixel-offline/desk/note")
	if len(files) != 1 {
		t.Fatalf("expected one complete backup, got %v", files)
	}
	for _, name := range []string{"cp", "diff", "sync"} {
		write(name, "exit 1")
		if deviceScript(t, root, backupDevice) == 0 {
			t.Fatal("ignored", name)
		}
		os.Remove(root + "/" + name)
		if entries, _ := os.ReadDir(backups); len(entries) != 1 {
			t.Errorf("%s left a partial copy", name)
		}
		if data, _ := os.ReadFile(files[0]); string(data) != "saved" {
			t.Fatal("removed completed backup")
		}
	}
}

func TestDoctorOldOrMissingTile(t *testing.T) {
	f := fakeKindle(t)
	os.MkdirAll(f.dir+"/us/documents", 0700)
	os.WriteFile(f.dir+"/ssh", []byte(`#!/bin/sh
for script do :; done
script=$(printf '%s' "$script" | sed "s|/mnt/us|$HOME/us|g")
exec sh -c "$script"
`), 0700)
	for _, tile := range []string{"", "echo opened >$HOME/opened\n", "if then"} {
		if tile != "" {
			os.WriteFile(f.dir+"/us/documents/OfflineDesk.sh", []byte(tile), 0700)
		}
		// A missing or old tile is a failure a script can see, not exit 0.
		report := f.fails(exitRefused, "doctor")
		if problem, _ := report["error"].(map[string]any); problem["code"] != "copy" {
			t.Fatal(report)
		}
		if _, err := os.Stat(f.dir + "/opened"); !os.IsNotExist(err) {
			t.Fatal("doctor opened desk")
		}
	}
}

func TestSetupFirstVisit(t *testing.T) {
	for _, evidence := range []string{"", "us/pixel-backups", "pair/peer.pem", "us/pixel-desk.used", "us/pixel-data/desk"} {
		root := t.TempDir()
		os.Mkdir(root+"/us", 0700)
		os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
		if evidence != "" {
			os.MkdirAll(root+"/"+evidence, 0700)
		}
		if deviceScript(t, root, backupDevice) != 0 {
			t.Fatal(evidence)
		}
		data, _ := os.ReadFile(root + "/us/pixel-desk.fresh")
		if (string(data) == "Pixel Companion\n") != (evidence == "") {
			t.Errorf("incorrect first visit for %q", evidence)
		}
	}
}

func TestDeleteAmbiguous(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
	for _, dir := range []string{"pixel-data", "pixel-offline"} {
		os.MkdirAll(root+"/us/"+dir+"/desk", 0700)
	}
	if deviceScript(t, root, deleteDesk) == 0 {
		t.Fatal("removed both desks")
	}
}

func TestBackupSpaceMessage(t *testing.T) {
	f := fakeKindle(t)
	os.WriteFile(f.dir+"/ssh", []byte("#!/bin/sh\nexit 19\n"), 0700)
	_, err := (kindle{Host: "root@reader"}).run(backupDevice)
	if err == nil || !strings.Contains(err.Error(), "space") || !strings.Contains(err.Error(), "backup") {
		t.Fatal(err)
	}
}

func TestMaintenanceLockRefused(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 1\n"), 0700)
	os.MkdirAll(root+"/us/pixel-data/desk", 0700)
	os.MkdirAll(root+"/us/pixel-install.123abc", 0700)
	files := []string{"pixel-data/desk/note", "pixel-install.123abc/partial", "pixel-desk.used", "SHA256SUMS"}
	for _, file := range files {
		os.WriteFile(root+"/us/"+file, []byte("keep"), 0600)
	}
	for _, script := range []string{idleReader, backupDevice, installDevice, uninstallDevice, deleteDesk} {
		if code := deviceScript(t, root, script); code != 15 {
			t.Fatalf("%s returned %d", strings.Split(script, "\n")[0], code)
		}
	}
	for _, file := range files {
		if data, _ := os.ReadFile(root + "/us/" + file); string(data) != "keep" {
			t.Fatal("changed while locked", file)
		}
	}
	if entries, _ := os.ReadDir(root + "/us"); len(entries) != 4 {
		t.Fatal("wrote while locked", entries)
	}
}

func TestSetupPairedBeforeFirstStart(t *testing.T) {
	for _, evidence := range []string{"", "pixel-desk.used", "pixel-backups", "pixel-data/desk", "pixel-offline/desk"} {
		root := t.TempDir()
		os.Mkdir(root+"/us", 0700)
		os.Mkdir(root+"/pair", 0700)
		os.WriteFile(root+"/pair/peer.pem", []byte("paired"), 0600)
		os.WriteFile(root+"/us/pixel-desk.fresh", nil, 0600)
		os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
		if evidence != "" {
			os.MkdirAll(root+"/us/"+evidence, 0700)
		}
		if deviceScript(t, root, backupDevice) != 0 {
			t.Fatal(evidence)
		}
		data, _ := os.ReadFile(root + "/us/pixel-desk.fresh")
		if (string(data) == "Pixel Companion\n") != (evidence == "") {
			t.Errorf("incorrect repair with %q", evidence)
		}
	}
}

func TestFreshMarkerBeforeDelete(t *testing.T) {
	for _, marker := range []string{"", "Pixel", "saved text"} {
		root := t.TempDir()
		os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
		os.MkdirAll(root+"/us/pixel-data/desk", 0700)
		note := root + "/us/pixel-data/desk/note"
		os.WriteFile(note, []byte("keep"), 0600)
		path := root + "/us/pixel-desk.fresh"
		os.WriteFile(path, []byte(marker), 0600)
		code := deviceScript(t, root, deleteDesk)
		data, _ := os.ReadFile(path)
		if marker == "" {
			if code != 0 || string(data) != "Pixel Companion\n" {
				t.Error("empty marker not repaired")
			}
		} else if saved, _ := os.ReadFile(note); code == 0 || string(saved) != "keep" || string(data) != marker {
			t.Error("deleted without a valid marker", marker)
		}
	}
}

func TestUninstallStaging(t *testing.T) {
	root := t.TempDir()
	os.WriteFile(root+"/flock", []byte("#!/bin/sh\nexit 0\n"), 0700)
	for _, prefix := range []string{"pixel-install.", "pixel-versions/new."} {
		for _, suffix := range []string{"abc123", "abc12", "abc1234"} {
			os.MkdirAll(root+"/us/"+prefix+suffix, 0700)
		}
		os.WriteFile(root+"/us/"+prefix+"123456", []byte("keep"), 0600)
		os.Symlink(root+"/us/"+prefix+"abc12", root+"/us/"+prefix+"abcdef")
	}
	if deviceScript(t, root, uninstallDevice) != 0 {
		t.Fatal("uninstall failed")
	}
	for _, prefix := range []string{"pixel-install.", "pixel-versions/new."} {
		for _, suffix := range []string{"abc123", "abc12", "abc1234", "123456", "abcdef"} {
			_, err := os.Lstat(root + "/us/" + prefix + suffix)
			if os.IsNotExist(err) != (suffix == "abc123") {
				t.Error("wrong cleanup", prefix+suffix)
			}
		}
	}
}

func TestUSBReaderOpen(t *testing.T) {
	root := t.TempDir()
	write := func(name, data string) {
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("lipc-get-prop", `#!/bin/sh
case "$2" in state) echo active;; activeApp) echo com.lab126.KPPMainApp;; *) echo 0;; esac`)
	write("sleep", `#!/bin/sh
read up rest <proc/uptime
echo "$((up+1)) 0" >proc/uptime`)
	write("wget", `#!/bin/sh
echo '{"ready":false,"first":true}'`)
	write("proc/uptime", "0 0")
	write("proc/31/status", "Name: reader")
	write("us/documents/OfflineDesk.sh", "echo duplicate >>opened")
	if err := os.Symlink("/var/tmp/pixel-run.abc123/pixel-offline/reader", root+"/proc/31/exe"); err != nil {
		t.Fatal(err)
	}
	if code := deviceScript(t, root, openReader); code != 15 {
		t.Fatal(code)
	}
	if data, _ := os.ReadFile(root + "/proc/uptime"); string(data) != "15 0\n" {
		t.Errorf("USB reader without helper waited %s", data)
	}
	write("proc/32/status", "Name: pilot\nPPid: 31")
	if code := deviceScript(t, root, homeReader); code != 0 {
		t.Errorf("first visit refused: %d", code)
	}
	if _, err := os.Stat(root + "/opened"); !os.IsNotExist(err) {
		t.Fatal("started twice")
	}
	// A new USB reader can be closing while it still holds the sleep setting.
	if err := os.Rename(root+"/proc/31", root+"/reader"); err != nil {
		t.Fatal(err)
	}
	write("us/documents/OfflineDesk.sh", "mv reader proc/31")
	write("wget", `#!/bin/sh
echo '{"ready":false}'`)
	write("lipc-get-prop", `#!/bin/sh
case "$2" in
 state) echo active;;
 activeApp) echo com.lab126.KPPMainApp;;
 *) if [ -d proc/31 ]; then echo 1; else echo 0; fi;;
esac`)
	if code := deviceScript(t, root, openReader); code != 13 {
		t.Fatalf("closing USB reader counted as open: %d", code)
	}
}
