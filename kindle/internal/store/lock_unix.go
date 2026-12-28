//go:build unix

package store

import (
	"os"
	"syscall"
)

// lockFolder waits until no other process works in the folder. The lock ends
// when the returned function runs or the process dies.
func lockFolder(folder *os.File) (func() error, error) {
	return func() error { return nil }, syscall.Flock(int(folder.Fd()), syscall.LOCK_EX)
}

func syncFolder(folder *os.File) error { return folder.Sync() }

// Rename replaces a file. See the other half in lock_windows.go.
func Rename(from, to string) error { return os.Rename(from, to) }
