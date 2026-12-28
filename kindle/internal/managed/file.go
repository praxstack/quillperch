//go:build darwin || linux

package managed

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

const maxSize = 64 << 10

func Load() Policy {
	if runtime.GOOS == "darwin" {
		return readFrom("/", "Library/Application Support/Quillperch/managed.json", 0)
	}
	return readFrom("/", "etc/quillperch/managed.json", 0)
}

// Only tests substitute a root directory and its owner. Check each directory
// before using it to look up the next name. An untrusted parent can replace
// even a read-only child, or make it look as if no rules were installed.
// Without the settings folder nobody has set rules here, so an odd mode on a
// system folder must not turn anything off.
func readFrom(root, relative string, uid uint32) Policy {
	untrusted := blocked("untrusted", "The managed settings cannot be trusted. Check the file and each folder on its path.")
	trusted := func(path string, info os.FileInfo) bool {
		stat, ok := info.Sys().(*syscall.Stat_t)
		return ok && stat.Uid == uid && info.Mode().Perm()&0022 == 0 && safeACL(path)
	}
	if _, err := os.Lstat(filepath.Join(root, filepath.Dir(relative))); os.IsNotExist(err) {
		return unrestricted("missing")
	}
	path := root
	for _, name := range strings.Split(relative, "/") {
		dir, err := os.Lstat(path)
		if err != nil || !dir.IsDir() || !trusted(path, dir) {
			return untrusted
		}
		path = filepath.Join(path, name)
	}
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return unrestricted("missing")
	}
	if err != nil || !info.Mode().IsRegular() || !trusted(path, info) {
		return untrusted
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return untrusted
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(info, opened) || !trusted(path, opened) {
		return untrusted
	}
	data, err := io.ReadAll(io.LimitReader(f, maxSize+1))
	if err != nil {
		return untrusted
	}
	if len(data) > maxSize {
		return blocked("invalid", "The managed settings file is too large.")
	}
	return parse(data)
}
