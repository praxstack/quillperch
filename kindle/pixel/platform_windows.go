package main

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"unsafe"
)

const noWait = 0

// deskAddress reads where the helper listens and the secret it asks for. See
// bindControl in kindle/offline/system_windows.go.
func deskAddress(path string) (address, key string, err error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", err
	}
	address, key, _ = strings.Cut(string(raw), " ")
	if at, err := netip.ParseAddrPort(address); err != nil || !at.Addr().IsLoopback() {
		return "", "", os.ErrInvalid
	}
	return address, key, nil
}

func dialDesk(ctx context.Context, d net.Dialer, path string) (net.Conn, error) {
	address, _, err := deskAddress(path)
	if err != nil {
		return nil, err
	}
	return d.DialContext(ctx, "tcp4", address)
}

func bringKey(r *http.Request, path string) {
	if _, key, err := deskAddress(path); err == nil {
		r.Header.Set("X-Pixel-Control", key)
	}
}

func notRunning(err error) bool {
	const refused = syscall.Errno(10061)
	return errors.Is(err, os.ErrNotExist) || errors.Is(err, refused)
}

// private is what Windows makes of everything in the user's own folders.
func private(os.FileInfo) bool { return true }

// detach keeps the helper running, without a window, after this tool ends.
func detach(cmd *exec.Cmd) {
	const noWindow, ownGroup = 0x08000000, 0x00000200
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: noWindow | ownGroup}
}

var lockFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("LockFileEx")

// lockTaken reports whether another process holds the lock.
func lockTaken(f *os.File) bool {
	const now, exclusive = 1, 2
	ok, _, _ := lockFileEx.Call(f.Fd(), now|exclusive, 0, 1, 0, uintptr(unsafe.Pointer(new(syscall.Overlapped))))
	return ok == 0
}
