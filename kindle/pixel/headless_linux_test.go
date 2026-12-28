package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestOpenStartsTheHelper(t *testing.T) {
	f := headless(t)
	bin := filepath.Join(f.dir, "bin")
	os.Mkdir(bin, 0700)
	// systemctl knows no service, and the browser notes what it was given.
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 5\n"), 0700)
	os.WriteFile(filepath.Join(bin, "xdg-open"), []byte("#!/bin/sh\necho \"$1\" >\"$(dirname \"$0\")/opened\"\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	exe, _ := os.Executable()
	beside := filepath.Join(filepath.Dir(exe), "desk-server")
	if err := os.Symlink(server, beside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(beside) })
	open := func() reply {
		var out, bad bytes.Buffer
		x := &tool{now: time.Now, out: &out}
		x.launch = x.startHelper
		if code := x.main([]string{"--json", "open"}, &bad); code != 0 {
			t.Fatal(code, out.String(), bad.String())
		}
		r := reply{}
		json.Unmarshal(out.Bytes(), &r)
		return r
	}
	t.Cleanup(func() { (&tool{client: newClient(f.socket)}).closeMac() })
	if r := open(); r["open"] != true {
		t.Fatal(r)
	}
	if raw, _ := os.ReadFile(filepath.Join(bin, "opened")); !strings.HasPrefix(string(raw), "http://127.0.0.1:8788/#") {
		t.Fatal(string(raw))
	}
	os.Remove(filepath.Join(bin, "xdg-open"))
	t.Setenv("PATH", bin+":/bin")
	if r := open(); r["open"] == true && r["url"] == nil {
		t.Fatal(r)
	}
}

func TestLoginService(t *testing.T) {
	f := headless(t)
	bin := filepath.Join(f.dir, "bin")
	os.Mkdir(bin, 0700)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte(`#!/bin/sh
dir=$(dirname "$0")
echo "$*" >>"$dir/asked"
case "$3" in
 enable) : >"$dir/on";;
 disable) rm "$dir/on";;
 is-enabled) [ -e "$dir/on" ];;
esac
`), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.dir, "config"))
	exe, _ := os.Executable()
	beside := filepath.Join(filepath.Dir(exe), "desk-server")
	f.fails(exitDown, "login", "on")
	os.WriteFile(beside, nil, 0700)
	t.Cleanup(func() { os.Remove(beside) })
	for _, step := range [][2]string{{"status", "off"}, {"on", "on"}, {"status", "on"}, {"off", "off"}, {"off", "off"}} {
		if got := f.ok("login", step[0])["login"]; got != step[1] {
			t.Fatal(step, got)
		}
		if step[0] == "on" {
			text, _ := os.ReadFile(unitPath())
			if !strings.Contains(string(text), `ExecStart="`+beside+`" -headless`) || !strings.Contains(string(text), `Environment="QUILLPERCH_DATA=`+f.dir) {
				t.Fatal(string(text))
			}
		}
	}
	if _, err := os.Lstat(unitPath()); !os.IsNotExist(err) {
		t.Fatal("the service file is still there", err)
	}
	if text, err := unit(`/a "b"/100%/$x`, ""); err != nil || !strings.Contains(text, `ExecStart="/a \"b\"/100%%/$$x" -headless`) {
		t.Fatal(text, err)
	}
	if _, err := unit("/a\nb", ""); err == nil {
		t.Fatal("a line break got into the service file")
	}
}

// The service keeps the folder it was set up with. Starting it for another
// folder would leave the asked desk closed.
func TestAServiceForAnotherFolderIsNotStarted(t *testing.T) {
	f := headless(t)
	bin := filepath.Join(f.dir, "bin")
	os.Mkdir(bin, 0700)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\necho \"$*\" >>\"$(dirname \"$0\")/asked\"\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(f.dir, "config"))
	exe, _ := os.Executable()
	beside := filepath.Join(filepath.Dir(exe), "desk-server")
	if err := os.Symlink(server, beside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(beside) })
	x := &tool{client: newClient(f.socket), now: time.Now}
	t.Cleanup(func() { x.closeMac() })
	os.MkdirAll(filepath.Dir(unitPath()), 0755)
	for _, folder := range []string{os.Getenv("QUILLPERCH_DATA"), "/another"} {
		text, err := unit(macHelper(), folder)
		if err != nil || os.WriteFile(unitPath(), []byte(text), 0644) != nil || x.startHelper() != nil {
			t.Fatal("did not start", err)
		}
		_, err = os.Lstat(filepath.Join(os.Getenv("QUILLPERCH_DATA"), "helper.log"))
		if own := folder != "/another"; own != os.IsNotExist(err) {
			t.Fatal(folder, "was started the wrong way", err)
		}
	}
	// Only a helper that answers can be closed again.
	for stop := time.Now().Add(8 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, _, err := x.client.send("GET", "/status", nil, time.Second); err == nil {
			break
		} else if time.Now().After(stop) {
			t.Fatal("the helper did not start", err)
		}
	}
	if asked, _ := os.ReadFile(filepath.Join(bin, "asked")); strings.Count(string(asked), "start") != 1 {
		t.Fatal(string(asked))
	}
}

// The log can be a link from a time when others could write to the folder.
func TestTheLogIsAlwaysANewFile(t *testing.T) {
	f := headless(t)
	bin := filepath.Join(f.dir, "bin")
	os.Mkdir(bin, 0700)
	os.WriteFile(filepath.Join(bin, "systemctl"), []byte("#!/bin/sh\nexit 5\n"), 0700)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	exe, _ := os.Executable()
	beside, theirs := filepath.Join(filepath.Dir(exe), "desk-server"), filepath.Join(f.dir, "theirs")
	if err := os.Symlink(server, beside); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(beside) })
	x := &tool{client: newClient(f.socket), now: time.Now}
	t.Cleanup(func() { x.closeMac() })
	folder := os.Getenv("QUILLPERCH_DATA")
	if os.WriteFile(theirs, []byte("theirs"), 0600) != nil || os.Mkdir(folder, 0700) != nil || os.Symlink(theirs, filepath.Join(folder, "helper.log")) != nil {
		t.Fatal("no link")
	}
	if err := x.startHelper(); err != nil {
		t.Fatal(err)
	}
	for stop := time.Now().Add(8 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, _, err := x.client.send("GET", "/status", nil, time.Second); err == nil {
			break
		} else if time.Now().After(stop) {
			t.Fatal("the helper did not start", err)
		}
	}
	if raw, _ := os.ReadFile(theirs); string(raw) != "theirs" {
		t.Fatal("emptied the file behind the link")
	}
}

func TestLinuxNeighbours(t *testing.T) {
	table := linuxARP(`IP address       HW type     Flags       HW address            Mask     Device
10.0.0.5         0x1         0x2         aa:bb:cc:dd:ee:0f     *        wlan0
10.0.0.6         0x1         0x0         00:00:00:00:00:00     *        wlan0
`)
	if got := parseARP(table, "wlan0"); len(got) != 1 || got["10.0.0.5"] != "aa:bb:cc:dd:ee:0f" {
		t.Fatal(got)
	}
}
