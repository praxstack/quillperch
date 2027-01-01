package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAwakeCLI(t *testing.T) {
	f := open(t, nil)
	f.fails(exitUsage, "awake", "never")
	for _, v := range []string{"auto", "always"} {
		f.ok("awake", v)
		if v == "auto" {
			if _, ok := f.state()["awake"]; ok {
				t.Fatal("Auto must omit awake")
			}
		} else {
			f.check(map[string]any{"awake": v})
		}
	}
}
func TestReaderControls(t *testing.T) {
	f := fakeKindle(t)
	f.ok("kindle", "connect", "root@reader")
	t.Setenv("FAIL", "book")
	if r := f.fails(exitRefused, "kindle", "open"); !strings.Contains(string(encode(r)), "--home") {
		t.Fatal(r)
	}
	t.Setenv("FAIL", "")
	for _, bad := range []string{"25", "-1", "1;exit", ""} {
		f.fails(exitUsage, "kindle", "light", bad)
	}
	script := `#!/bin/sh
for script do :; done
case "$script" in
 *OfflineDesk.sh*) case "$script" in *"appmgrd start"*"KPPMainApp"*) ;; *) exit 11;; esac
 case "$script" in *kill*) exit 1;; esac;;
 *flIntensity*) echo 24;;
 *) exit 1;;
esac
`
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.ok("kindle", "open", "--home")
	for _, v := range []string{"show", "24"} {
		if f.ok("kindle", "light", v)["light"] != 24.0 {
			t.Fatal(v)
		}
	}
	f.fails(exitRefused, "kindle", "light", "0")
}
func TestLoginCLI(t *testing.T) {
	if !mac {
		t.Skip("headless_test.go covers the login service")
	}
	f := fakeKindle(t)
	exe := filepath.Join(f.dir, "Applications", "Quillperch.app", "Contents", "MacOS", "PixelCompanion")
	if err := os.MkdirAll(filepath.Dir(exe), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte(`#!/bin/sh
[ "$1" = --pixel-login ] || exit 1
case "$2" in status) echo off;; on) echo approval;; off) echo off;; *) exit 1;; esac
`), 0700); err != nil {
		t.Fatal(err)
	}
	for arg, want := range map[string]string{"on": "approval", "status": "off", "off": "off"} {
		if got := f.ok("login", arg)["login"]; got != want {
			t.Fatal(arg, got)
		}
	}
	f.fails(exitUsage, "login", "maybe")
}

func TestKindleMoves(t *testing.T) {
	f := fakeKindle(t)
	// Simulate a local network. No real network or SSH calls.
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	addr := "192.168.7.9"
	looked := false
	readerNeighbors = func(host string) map[string]string {
		looked = true
		table := "? (192.168.7.9) at 0:11:22:33:44:55 on en0 ifscope [ethernet]\n"
		if addr != "192.168.7.9" {
			table = "? (192.168.7.9) at aa:11:22:33:44:55 on en0 ifscope [ethernet]\n"
			table += "? (" + addr + ") at 00:11:22:33:44:55 on en0 ifscope [ethernet]\n"
		}
		return parseARP(table, "en0")
	}
	script := `#!/bin/sh
echo "$*" >>"$HOME/ssh.log"
case "$*" in *StrictHostKeyChecking=yes*) ;; *) exit 1;; esac
case "$*" in *"root@192.168.7.5 "*) case "$*" in *HostKeyAlias=192.168.7.9*) ;; *) exit 1;; esac;; esac
[ "$FAIL" != changed ] || { echo "Host key verification failed" >&2; exit 255; }
for script do :; done
[ "$script" = true ] || printf 'active\nHome\n1\n48\n1\n{}\n'
`
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.ok("kindle", "connect", "root@"+addr)
	config := filepath.Join(f.dir, "kindle.json")
	read := func(path string) string {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	before := read(config)
	if !strings.Contains(before, "00:11:22:33:44:55") {
		t.Fatal(before)
	}
	os.Remove(filepath.Join(f.dir, "ssh.log"))
	addr = "192.168.7.5"
	t.Setenv("FAIL", "changed")
	f.fails(exitRefused, "kindle", "status")
	if read(config) != before {
		t.Fatal("saved unverified address")
	}
	log := filepath.Join(f.dir, "ssh.log")
	if attempts := read(log); !strings.Contains(attempts, "root@"+addr+" true") ||
		!strings.Contains(attempts, "root@192.168.7.9 true") || strings.Count(attempts, "\n") != 2 {
		t.Fatal("expected both pinned probes", attempts)
	}
	if err := os.Remove(log); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAIL", "")
	f.ok("kindle", "status")
	if !looked || strings.Contains(read(filepath.Join(f.dir, "ssh.log")), "root@192.168.7.9 ") || !strings.Contains(read(config), "root@"+addr) {
		t.Fatal("wrong target or lost address")
	}
}

func TestMissingOrAmbiguousKindleOnlyTriesSavedAddress(t *testing.T) {
	f := fakeKindle(t)
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	const mac = "02:11:22:33:44:55"
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte("#!/bin/sh\necho \"$*\" >>\"$HOME/contacted\"\nexit 255\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, table := range []map[string]string{
		nil,
		{"192.168.7.9": "02:11:22:33:44:54", "192.168.89.7": mac},
		{"192.168.7.5": mac, "192.168.7.6": mac},
	} {
		readerNeighbors = func(string) map[string]string { return table }
		k := kindle{Host: "root@192.168.7.9", MAC: mac}
		if err := new(tool).verify(&k, ""); err == nil {
			t.Fatal("unverified move", table)
		}
	}
	log, err := os.ReadFile(filepath.Join(f.dir, "contacted"))
	if err != nil || strings.Count(string(log), "\n") != 3 || strings.Count(string(log), "-- root@192.168.7.9 true") != 3 || strings.Count(string(log), "StrictHostKeyChecking=yes") != 3 {
		t.Fatal("expected only pinned saved address", err, string(log))
	}
}

func TestNewHardwareOrNoLinkDoesNotBlockSSH(t *testing.T) {
	f := fakeKindle(t)
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	const host = "192.168.7.9"
	const mac = "02:11:22:33:44:55"
	table := map[string]string{host: mac}
	readerNeighbors = func(string) map[string]string { return table }
	script := `#!/bin/sh
case "$*" in *StrictHostKeyChecking=yes*"-- root@192.168.7.9 "*) ;; *) exit 1;; esac
[ "$FAIL" != down ] || exit 255
for script do :; done
[ "$script" = true ] || printf 'active\nHome\n1\n48\n1\n{}\n'
`
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.ok("kindle", "connect", "root@"+host)
	table = nil
	f.ok("kindle", "status")
	table = map[string]string{host: "02:11:22:33:44:66"}
	f.ok("kindle", "status")
	config := filepath.Join(f.dir, "kindle.json")
	if data, _ := os.ReadFile(config); !strings.Contains(string(data), table[host]) {
		t.Fatal("did not learn verified change", string(data))
	}
	table = map[string]string{}
	f.ok("kindle", "connect", "root@"+host)
	if data, _ := os.ReadFile(config); strings.Contains(string(data), "mac") {
		t.Fatal("carried old address", string(data))
	}
	t.Setenv("FAIL", "down")
	result := string(encode(f.fails(exitDown, "kindle", "status")))
	if !strings.Contains(result, "asleep") || !strings.Contains(result, "sync") {
		t.Fatal(result)
	}
}

func TestSyncAddressBeforeOldAddressWithOriginalPin(t *testing.T) {
	f := fakeKindle(t)
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	readerNeighbors = func(string) map[string]string { return nil }
	script := `#!/bin/sh
echo "$*" >> "$HOME/ssh.log"
case "$*" in *StrictHostKeyChecking=yes*) ;; *) exit 1;; esac
case "$*" in
 *"root@192.168.7.9 "*) [ "$FAIL" = first ] || [ "$FAIL" = changed ] || exit 1;;
 *"root@10.1.2.3 "*) case "$*" in *"HostKeyAlias=[192.168.7.9]:2222"*) ;; *) exit 1;; esac;;
 *) exit 1;;
esac
[ "$FAIL" != changed ] || { echo "Host key verification failed" >&2; exit 255; }
for script do :; done
[ "$script" = true ] || printf 'active\nHome\n1\n48\n1\n{}\n'
`
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAIL", "first")
	f.ok("kindle", "connect", "root@192.168.7.9", "-o", "Port=2222")
	path := filepath.Join(f.dir, "reader-ip")
	if err := os.WriteFile(path, []byte("10.1.2.3"), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(f.dir, "kindle.json")
	before, _ := os.ReadFile(config)
	t.Setenv("FAIL", "changed")
	f.fails(exitRefused, "kindle", "status")
	if after, _ := os.ReadFile(config); string(before) != string(after) {
		t.Fatal("unverified move")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("kept a rejected hint")
	}
	// A new paired sync supplies the hint again.
	if err := os.WriteFile(path, []byte("10.1.2.3"), 0600); err != nil {
		t.Fatal(err)
	}
	beforeRetry, _ := os.ReadFile(filepath.Join(f.dir, "ssh.log"))
	if strings.Count(string(beforeRetry), "-- root@192.168.7.9 true") != 2 {
		t.Fatal("expected connect and saved fallback", string(beforeRetry))
	}
	t.Setenv("FAIL", "")
	f.ok("kindle", "status")
	after, _ := os.ReadFile(config)
	log, _ := os.ReadFile(filepath.Join(f.dir, "ssh.log"))
	if strings.Contains(strings.TrimPrefix(string(log), string(beforeRetry)), "-- root@192.168.7.9 ") || !strings.Contains(string(after), "root@10.1.2.3") {
		t.Fatal(string(log), string(after))
	}
}

func TestDiscoveryFallback(t *testing.T) {
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	readerNeighbors = func(string) map[string]string { return nil }
	for _, tc := range []struct {
		name, saved, hint, result, attempts string
	}{
		{"wrong key", "192.168.1.8", "bad", "ok", "10.1.2.3 192.168.1.8"},
		{"refused", "192.168.1.8", "refused", "ok", "10.1.2.3 192.168.1.8"},
		{"config name", "reader", "bad", "ok", "reader"},
		{"both wrong", "192.168.1.8", "bad", "bad", "10.1.2.3 192.168.1.8"},
		{"saved offline", "192.168.1.8", "bad", "down", "10.1.2.3 192.168.1.8"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := fakeKindle(t)
			script := `#!/bin/sh
case "$*" in *StrictHostKeyChecking=yes*ControlPath=none*) ;; *) exit 1;; esac
args="$*"
while [ "$1" != -- ]; do shift; done
host=${2#root@}
if [ "$3" = true ]; then echo "$host" >>"$HOME/tries"; else echo "$host" >>"$HOME/actions"; fi
case "$host" in
 reader) case "$args" in *HostKeyAlias=*) exit 1;; esac;;
 10.1.2.3) case "$args" in *HostKeyAlias=192.168.1.8*|*HostKeyAlias=reader*) ;; *) exit 1;; esac
 RESULT="$HINT";;
esac
case "$RESULT" in
 bad) echo 'Host key verification failed' >&2; exit 255;;
 refused) exit 1;;
 down) exit 255;;
esac
[ "$3" = true ] || printf 'active\nHome\n1\n48\n1\n{}\n'
`
			if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("RESULT", "ok")
			f.ok("kindle", "connect", "root@"+tc.saved)
			if err := os.Remove(filepath.Join(f.dir, "tries")); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(f.dir, "reader-ip")
			if err := os.WriteFile(path, []byte("10.1.2.3"), 0600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HINT", tc.hint)
			t.Setenv("RESULT", tc.result)
			code, reply := f.try("", "kindle", "status")
			log, _ := os.ReadFile(filepath.Join(f.dir, "tries"))
			actions, _ := os.ReadFile(filepath.Join(f.dir, "actions"))
			want := map[string]int{"ok": exitOK, "bad": exitRefused, "down": exitDown}[tc.result]
			if code != want || strings.Contains(string(encode(reply)), "host key") != (tc.result == "bad") ||
				strings.Join(strings.Fields(string(log)), " ") != tc.attempts ||
				(tc.result == "ok" && string(actions) != tc.saved+"\n") || (tc.result != "ok" && len(actions) != 0) {
				t.Errorf("tries %q actions %q reply %v", log, actions, reply)
			}
			if _, err := os.Stat(path); os.IsNotExist(err) != (tc.hint == "bad" && tc.saved != "reader") {
				t.Errorf("wrong hint retention: %v", err)
			}
		})
	}
}
