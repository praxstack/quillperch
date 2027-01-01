//go:build unix

package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"syscall"
)

const noWait = syscall.O_NONBLOCK // a named pipe cannot hang the tool

func dialDesk(ctx context.Context, d net.Dialer, path string) (net.Conn, error) {
	return d.DialContext(ctx, "unix", path)
}

// bringKey has nothing to add: the kernel tells the desk who is asking.
func bringKey(*http.Request, string) {}

func notRunning(err error) bool {
	return errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ENOTDIR)
}

// private reports whether other accounts are kept out.
func private(info os.FileInfo) bool {
	want := os.FileMode(0600)
	if info.IsDir() {
		want = 0700
	}
	return info.Mode().Perm() == want
}

func detach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }

// lockTaken reports whether another process holds the lock.
func lockTaken(f *os.File) bool {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil
}
