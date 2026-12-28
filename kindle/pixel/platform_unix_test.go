//go:build !windows

package main

import (
	"os"
	"os/exec"
	"syscall"
	"testing"
)

func skipHere() {}

// askToStop is how the system ends a program when the user logs out.
func askToStop(cmd *exec.Cmd) { cmd.Process.Signal(os.Interrupt) }

func interrupt(*testing.T) { syscall.Kill(os.Getpid(), syscall.SIGINT) }

func holdLock(t *testing.T, f *os.File) {
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
}
