package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every SSH failure used to read "The Kindle may be asleep".
func TestSSHFailuresSayWhatToDo(t *testing.T) {
	old := readerNeighbors
	defer func() { readerNeighbors = old }()
	readerNeighbors = func(string) map[string]string { return nil }
	f := fakeKindle(t)
	script := `#!/bin/sh
case "$*" in *ConnectTimeout=*) ;; *) echo "no limit" >&2; exit 1;; esac
[ -z "$SAY" ] || { echo "$SAY" >&2; exit 255; }
printf 'active\nHome\n1\n48\n1\n{}\n'
`
	if err := os.WriteFile(filepath.Join(f.dir, "ssh"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	f.ok("kindle", "connect", "root@192.168.7.9")
	// A paired Kindle that moved. The old address answers nothing useful.
	if err := os.WriteFile(filepath.Join(f.dir, "reader-ip"), []byte("10.1.2.3"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		say, want string
		code      int
	}{
		{"ssh: connect to host 10.1.2.3 port 22: Connection refused", "SSH over Wi-Fi", exitDown},
		{"root@10.1.2.3: Permission denied (publickey).", here("does not accept this Mac's SSH key"), exitRefused},
		{"ssh: connect to host 10.1.2.3 port 22: Operation timed out", "asleep", exitDown},
	} {
		t.Setenv("SAY", tc.say)
		got := string(encode(f.fails(tc.code, "kindle", "status")))
		if !strings.Contains(got, tc.want) || strings.Contains(got, "asleep") != (tc.want == "asleep") {
			t.Errorf("%s\nsaid %s", tc.say, got)
		}
	}
}

// Each setup keeps a copy of the desk. The programs beside it made every copy
// tens of megabytes, and nothing removed them.
func TestOldBackupsKeepTheWritingOnly(t *testing.T) {
	root := t.TempDir()
	for _, dir := range []string{"us/pixel-offline/app", "us/pixel-data/desk", "us/documents", "pair", "proc"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"us/pixel-offline/reader": "program", "us/pixel-offline/pilot": "program", "us/pixel-offline/panel": "program",
		"us/pixel-offline/app/index.html": "page", "us/pixel-data/desk/state.A": "my words",
		"flock": "#!/bin/sh\nexit 0\n",
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for range 5 {
		if code := deviceScript(t, root, backupDevice); code != 0 {
			t.Fatal("backup failed", code)
		}
	}
	count := func(name string) int {
		found, _ := filepath.Glob(filepath.Join(root, "us/pixel-backups/save.*", name))
		return len(found)
	}
	if words, programs := count("pixel-data/desk/state.A"), count("pixel-offline/pilot"); words != 5 || programs != 3 {
		t.Fatalf("%d copies of the writing and %d of the program", words, programs)
	}
	if count("pixel-offline/reader") != 3 || count("pixel-offline/panel") != 3 {
		t.Fatal("left a program behind")
	}
}
