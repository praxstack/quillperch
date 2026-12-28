package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// The Kindle's library cannot change an entry it has. A tile with a new name or
// cover is taken out, scanned, put back and scanned again. Any other update
// leaves the library alone, and the tile is there again whatever goes wrong.
func TestSetupListsAChangedTileAgain(t *testing.T) {
	const old = "#!/bin/sh\n# Name: Quillperch\n# Author: Quillperch\n# Icon: one\numask 077\necho 1\n"
	for _, tc := range []struct {
		name, before, after, scanner string
		scans                        string
		next                         string // what a second setup tells the library
	}{
		{"new cover", old, strings.Replace(old, "Icon: one", "Icon: two", 1), "", "gone\nthere\n", ""},
		{"new name", old, strings.Replace(old, "Name: Quillperch", "Name: Other", 1), "", "gone\nthere\n", ""},
		{"new program", old, strings.Replace(old, "echo 1", "echo 2", 1), "", "", ""},
		{"first install", "", old, "", "", ""},
		{"no answer", old, strings.Replace(old, "Icon: one", "Icon: two", 1), "exit 1", "gone\nthere\n", ""},
		{"cut off", old, strings.Replace(old, "Icon: one", "Icon: two", 1), "kill -TERM $PPID", "gone\n", "gone\nthere\n"},
		{"killed", old, strings.Replace(old, "Icon: one", "Icon: two", 1), "kill -KILL $PPID; exit", "gone\n", "gone\nthere\n"},
	} {
		root := t.TempDir()
		write := func(name, data string) {
			t.Helper()
			if err := os.WriteFile(root+"/"+name, []byte(data), 0700); err != nil {
				t.Fatal(err)
			}
		}
		os.MkdirAll(root+"/us/documents", 0700)
		os.MkdirAll(root+"/proc", 0700)
		tile := root + "/us/documents/OfflineDesk.sh"
		if tc.before != "" {
			write("us/documents/OfflineDesk.sh", tc.before)
		}
		write("flock", "#!/bin/sh\nexit 0\n")
		write("sleep", "#!/bin/sh\nexit 0\n")
		write("sha256sum", "#!/bin/sh\nexec shasum -a 256 \"$@\"\n")
		library := `#!/bin/sh
[ "$1 $2 $3" = "com.lab126.scanner reScanFile ` + tile + `" ] || exit 9
if [ -e "$3" ]; then echo there; else echo gone; fi >>"` + root + `/scans"
` + tc.scanner + "\n"
		write("lipc-set-prop", library)
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		sums := fmt.Sprintf("%x  documents/OfflineDesk.sh\n", sha256.Sum256([]byte(tc.after)))
		for _, file := range [][2]string{{"documents/OfflineDesk.sh", tc.after}, {"SHA256SUMS", sums}} {
			tw.WriteHeader(&tar.Header{Name: file[0], Mode: 0700, Size: int64(len(file[1]))})
			tw.Write([]byte(file[1]))
		}
		tw.Close()
		script := strings.NewReplacer("/mnt/us", root+"/us", "/proc/", root+"/proc/", "/tmp/pixel-tile.lock", root+"/tile.lock").Replace(installDevice)
		stopped := strings.HasPrefix(tc.scanner, "kill")
		setup := func(fails bool, scans string) {
			cmd := exec.Command("sh", "-c", script)
			cmd.Dir, cmd.Stdin = root, bytes.NewReader(b.Bytes())
			cmd.Env = append(os.Environ(), "PATH="+root+":"+os.Getenv("PATH"))
			if out, err := cmd.CombinedOutput(); (err != nil) != fails {
				t.Errorf("%s: %v %s", tc.name, err, out)
			}
			if told, _ := os.ReadFile(root + "/scans"); string(told) != scans {
				t.Errorf("%s: the library was told %q", tc.name, told)
			}
			os.Remove(root + "/scans")
			if data, _ := os.ReadFile(tile); string(data) != tc.after && tc.name != "killed" {
				t.Errorf("%s: the tile is now %q", tc.name, data)
			}
		}
		setup(stopped, tc.scans)
		// The next setup finishes what one that was cut off could not.
		write("lipc-set-prop", strings.Replace(library, tc.scanner, "", 1))
		setup(false, tc.next)
		if data, _ := os.ReadFile(tile); string(data) != tc.after {
			t.Errorf("%s: the tile is at last %q", tc.name, data)
		}
		left, _ := os.ReadDir(root + "/us")
		for _, entry := range left {
			if strings.HasPrefix(entry.Name(), "pixel-install.") {
				t.Errorf("%s: left %s", tc.name, entry.Name())
			}
		}
	}
}
