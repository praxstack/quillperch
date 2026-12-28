package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// lockFolder waits until no other process works in the folder. Windows locks
// files only, so a file in this user's temporary folder stands for the folder.
func lockFolder(folder *os.File) (func() error, error) {
	path, err := filepath.Abs(folder.Name())
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256([]byte(strings.ToLower(path)))
	f, err := os.OpenFile(filepath.Join(os.TempDir(), "quillperch-"+hex.EncodeToString(sum[:16])+".lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	const exclusive = 2
	if ok, _, err := lockFileEx.Call(f.Fd(), exclusive, 0, 1, 0, uintptr(unsafe.Pointer(new(syscall.Overlapped)))); ok == 0 {
		return nil, errors.Join(err, f.Close())
	}
	return f.Close, nil
}

// Windows has no way to sync a folder. NTFS keeps a journal of names instead.
func syncFolder(*os.File) error { return nil }

// Rename replaces a file. While anything has one of the two open, Windows
// refuses, so a virus scanner could fail a save. Such a hold lasts a moment.
func Rename(from, to string) error {
	for wait := 5 * time.Millisecond; ; wait *= 2 {
		err := os.Rename(from, to)
		held := errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, syscall.Errno(32)) // sharing violation
		if !held || wait > time.Second {
			return err
		}
		time.Sleep(wait)
	}
}
