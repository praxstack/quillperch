//go:build darwin || linux

package managed

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

func TestManagedTrust(t *testing.T) {
	for _, kind := range []string{"missing", "never managed", "valid", "bad owner", "group write", "other write", "writable parent", "writable grandparent", "parent link", "file link", "dangling", "directory", "fifo", "large", "invalid"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			parent := filepath.Join(root, "school")
			file := filepath.Join(parent, "managed.json")
			uid := uint32(os.Geteuid())
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			must(os.Mkdir(parent, 0755))
			must(os.WriteFile(file, []byte(`{"pairing":false}`), 0644))
			want := "untrusted"
			switch kind {
			case "missing":
				must(os.Remove(file))
				want = "missing"
			case "never managed":
				must(os.RemoveAll(parent))
				must(os.Chmod(root, 0777))
				want = "missing"
			case "valid":
				want = "valid"
			case "bad owner":
				uid++
			case "group write":
				must(os.Chmod(file, 0664))
			case "other write":
				must(os.Chmod(file, 0646))
			case "writable parent":
				must(os.Chmod(parent, 0775))
			case "writable grandparent":
				must(os.Chmod(root, 0702))
			case "parent link":
				must(os.Rename(parent, parent+".real"))
				must(os.Symlink(parent+".real", parent))
			case "file link", "dangling":
				must(os.Rename(file, file+".real"))
				must(os.Symlink(file+".real", file))
				if kind == "dangling" {
					must(os.Remove(file + ".real"))
				}
			case "directory":
				must(os.Remove(file))
				must(os.Mkdir(file, 0755))
			case "fifo":
				must(os.Remove(file))
				must(syscall.Mkfifo(file, 0600))
			case "large":
				must(os.Truncate(file, 1<<20))
				want = "invalid"
			case "invalid":
				must(os.WriteFile(file, []byte("{"), 0644))
				want = "invalid"
			}
			p := readFrom(root, "school/managed.json", uid)
			if p.Status != want || p.Pairing != (want == "missing") || p.MCP != (want == "missing" || want == "valid") || (!p.MCP && (p.Reason == "" || p.Allows("ics"))) {
				t.Fatalf("want %s, got %+v", want, p)
			}
		})
	}
}
