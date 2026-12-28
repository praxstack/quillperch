//go:build !darwin

package main

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// headless runs the real helper alone, as on a computer without the Mac app.
func headless(t *testing.T) *fixture {
	t.Helper()
	dir, err := os.MkdirTemp("", "px")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("QUILLPERCH_DATA", filepath.Join(dir, "data"))
	f := &fixture{t: t, dir: dir, socket: defaultSocket()}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return f
}

func (f *fixture) start() (*exec.Cmd, *bytes.Buffer) {
	f.t.Helper()
	cmd := exec.Command(server, "-headless")
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if err := cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	for stop := time.Now().Add(8 * time.Second); time.Now().Before(stop); time.Sleep(20 * time.Millisecond) {
		if _, _, err := newClient(f.socket).send("GET", "/status", nil, time.Second); err == nil {
			return cmd, &said
		}
	}
	f.t.Fatal("the helper did not start", said.String())
	return nil, nil
}

func TestHeadlessDesk(t *testing.T) {
	f := headless(t)
	cmd, said := f.start()
	if info, err := os.Stat(os.Getenv("QUILLPERCH_DATA")); err != nil || !private(info) {
		t.Fatal(info, err)
	}
	f.ok("task", "set", "1", "Read")
	for _, args := range [][]string{{"calendar", "list"}, {"screenshot"}} {
		if r := f.fails(exitRefused, args...); !strings.Contains(string(encode(r)), "Only Quillperch on a Mac") {
			t.Fatal(r)
		}
	}

	// Each page gets its own key. The newer page locks the older one.
	browser := func() (func(route, key, body string) int, string) {
		var reply struct{ URL string }
		if err := newClient(f.socket).json("POST", "/page", nil, time.Second, &reply); err != nil {
			t.Fatal(err)
		}
		origin, key, _ := strings.Cut(reply.URL, "/#")
		cookie := ""
		post := func(route, header, body string) int {
			r, _ := http.NewRequest("POST", origin+"/v2/"+route, strings.NewReader(body))
			r.Header.Set("Origin", origin)
			r.Header.Set("X-Pixel", header)
			r.Header.Set("Cookie", cookie)
			w, err := http.DefaultClient.Do(r)
			if err != nil {
				t.Fatal(err)
			}
			io.Copy(io.Discard, w.Body)
			w.Body.Close()
			if set := w.Header.Get("Set-Cookie"); route == "session" && set != "" {
				cookie, _, _ = strings.Cut(set, ";")
			}
			return w.StatusCode
		}
		return post, key
	}
	first, key := browser()
	if first("session", "open", key) != 200 || first("session", "open", key) != 403 || first("view", "view", "") != 200 {
		t.Fatal("the first page did not open once")
	}
	second, key := browser()
	if first("view", "view", "") != 200 {
		t.Fatal("asking for a page locked the open one before the new one was used")
	}
	if second("session", "open", key) != 200 || second("view", "view", "") != 200 || first("view", "view", "") != 403 {
		t.Fatal("two pages were open at once")
	}

	// It stops cleanly when the system asks, and finds the desk again.
	askToStop(cmd)
	if err := cmd.Wait(); err != nil || said.Len() != 0 {
		t.Fatal(err, said.String())
	}
	if _, err := os.Lstat(f.socket); !os.IsNotExist(err) {
		t.Fatal("socket left behind", err)
	}
	cmd, _ = f.start()
	f.check(map[string]any{"tasks": []string{"Read", "", "", ""}})

	// A second helper leaves the first one alone.
	if out, err := exec.Command(server, "-headless").CombinedOutput(); err == nil {
		t.Fatal("two helpers ran on one desk", string(out))
	}
	if err := (&tool{client: newClient(f.socket)}).closeMac(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
}

func TestADamagedDeskIsNotReplaced(t *testing.T) {
	f := headless(t)
	cmd, _ := f.start()
	askToStop(cmd)
	cmd.Wait()
	desk := filepath.Join(os.Getenv("QUILLPERCH_DATA"), "desk")
	for _, name := range []string{"state.A", "state.B"} {
		if err := os.WriteFile(filepath.Join(desk, name), []byte("damaged"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command(server, "-headless").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "cannot open desk safely") {
		t.Fatal(err, string(out))
	}
	if raw, _ := os.ReadFile(filepath.Join(desk, "state.A")); string(raw) != "damaged" {
		t.Fatal("the damaged desk was written to")
	}
}

// The present desk stays beside the restored one, and the helper goes on.
func TestRestore(t *testing.T) {
	f := headless(t)
	exe, _ := os.Executable()
	beside := filepath.Join(filepath.Dir(exe), filepath.Base(server))
	program, err := os.ReadFile(server)
	if _, there := os.Stat(beside); there != nil && err == nil {
		err = os.WriteFile(beside, program, 0700)
		t.Cleanup(func() { os.Remove(beside) })
	}
	if err != nil {
		t.Fatal(err)
	}
	f.start()
	f.ok("task", "set", "1", "Before")
	file := filepath.Join(f.dir, "a.json")
	code := f.ok("backup", file)["code"].(string)
	f.ok("task", "set", "1", "After")
	if r := f.ok("restore", file); r["restored"] != false || r["code"] != code {
		t.Fatal(r)
	}
	f.fails(exitRefused, "restore", file, "--confirm", "000000000000")
	f.check(map[string]any{"tasks": []string{"After", "", "", ""}})
	os.WriteFile(filepath.Join(f.dir, "b.json"), []byte("{}"), 0600)
	f.fails(exitRefused, "restore", filepath.Join(f.dir, "b.json"))

	r := f.ok("restore", file, "--confirm", code)
	f.start()
	f.check(map[string]any{"tasks": []string{"Before", "", "", ""}})
	if _, err = os.Stat(filepath.Join(r["before"].(string), "state.A")); err != nil {
		t.Fatal("the earlier desk is gone", err)
	}
}

// Connected apps are asked again in the background, with no page and no command
// to set it off. An assistant's settings file shows it without a network.
func TestHeadlessKeepsConnectorsFresh(t *testing.T) {
	f := headless(t)
	t.Setenv("HOME", f.dir)
	t.Setenv("USERPROFILE", f.dir)
	if err := os.Mkdir(filepath.Join(f.dir, ".codex"), 0700); err != nil {
		t.Fatal(err)
	}
	settings := "[mcp_servers.pixel-desk]\ncommand = \"pixel\"\nargs = [\"mcp\"]\n"
	if err := os.WriteFile(filepath.Join(f.dir, ".codex", "config.toml"), []byte(settings), 0600); err != nil {
		t.Fatal(err)
	}
	f.start()
	said := ""
	for stop := time.Now().Add(8 * time.Second); time.Now().Before(stop); time.Sleep(50 * time.Millisecond) {
		body, _, err := newClient(f.socket).send("POST", "/connect", []byte(`{"action":"list"}`), time.Second)
		if said = string(body); err == nil && strings.Contains(said, `"connected"`) {
			return
		}
	}
	t.Fatal("no connector was looked at", said)
}

// An open folder can hold a link in the log's place.
func TestStartingLeavesAnOpenFolderAlone(t *testing.T) {
	f := headless(t)
	folder := os.Getenv("QUILLPERCH_DATA")
	log := filepath.Join(folder, "helper.log")
	if os.Mkdir(folder, 0700) != nil || os.WriteFile(log, []byte("theirs"), 0600) != nil || os.Chmod(folder, 0777) != nil {
		t.Fatal("no folder")
	}
	if info, err := os.Stat(folder); err != nil || private(info) {
		t.Skip("this system keeps no such mode")
	}
	exe, _ := os.Executable()
	beside := filepath.Join(filepath.Dir(exe), filepath.Base(server))
	if _, err := os.Stat(beside); err != nil {
		program, _ := os.ReadFile(server)
		if err := os.WriteFile(beside, program, 0700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.Remove(beside) })
	}
	x := &tool{client: newClient(f.socket), now: time.Now}
	if err := x.startHelper(); err == nil {
		x.client.send("POST", "/close", nil, time.Second)
		t.Fatal("started there")
	}
	if raw, _ := os.ReadFile(log); string(raw) != "theirs" {
		t.Fatal("emptied the file")
	}
}
