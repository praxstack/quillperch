package managed

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestManagedExtendedACL(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "managed.json")
	if err := os.WriteFile(file, []byte("{}"), 0644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("/bin/chmod", "+a", "everyone allow write", file).CombinedOutput(); err != nil {
		t.Fatalf("set test ACL: %s %v", out, err)
	}
	if got := readFrom(root, "managed.json", uint32(os.Geteuid())); got.Status != "untrusted" {
		t.Fatalf("accepted extended permissions: %+v", got)
	}
}
