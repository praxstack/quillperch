//go:build unix

package main

import (
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"unsafe"
)

// What the helper asks of the system, in the words of each one. The other half
// is system_windows.go.
const (
	noFollow   = syscall.O_NOFOLLOW // refuse a linked name
	noWait     = syscall.O_NONBLOCK // a named pipe cannot hang the desk
	folderOnly = syscall.O_DIRECTORY
)

var errBusy error = syscall.EWOULDBLOCK
var errNoSwap error = syscall.ENOTSUP

var syncFolder = (*os.File).Sync

func ownedBy(info os.FileInfo, user uint32) bool {
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Uid == user
}

func ownedByUser(info os.FileInfo) bool { return ownedBy(info, uint32(os.Getuid())) }

// onlyMine reports whether just this user can use the file or folder.
func onlyMine(info os.FileInfo) bool {
	want := os.FileMode(0600)
	if info.IsDir() {
		want = 0700
	}
	return info.Mode().Perm() == want && ownedBy(info, uint32(os.Geteuid()))
}

// closeToOthers refuses an open folder, before anything in it is trusted. The
// helper makes its own with mode 0700.
func closeToOthers(folder string) error {
	info, err := os.Lstat(folder)
	if err != nil || !info.IsDir() || !closedToOthers(info) || !ownedByUser(info) {
		return errControl
	}
	return nil
}

func closedToOthers(info os.FileInfo) bool { return info.Mode().Perm()&0077 == 0 }

// bindControl makes the socket. The caller holds the lock, so an older one was
// left by a desk that is gone.
func bindControl(path string) (net.Listener, error) {
	if old, err := os.Lstat(path); err == nil {
		if old.Mode().Type() != os.ModeSocket || !ownedByUser(old) || os.Remove(path) != nil {
			return nil, errControl
		}
	} else if !os.IsNotExist(err) {
		return nil, errControl
	}
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, errControl
	}
	ln.SetUnlinkOnClose(false)
	if os.Chmod(path, 0600) != nil {
		ln.Close()
		os.Remove(path)
		return nil, errControl
	}
	return ln, nil
}

// controlKey has nothing to add: the kernel says who is connected.
func controlKey(_ string, routes http.Handler) http.Handler { return routes }

// lockFile does not wait. A taken lock gives errBusy.
func lockFile(f *os.File, exclusive bool) error {
	mode := syscall.LOCK_SH
	if exclusive {
		mode = syscall.LOCK_EX
	}
	return syscall.Flock(int(f.Fd()), mode|syscall.LOCK_NB)
}

// leaseFolder locks an open folder. Closing the result ends the lock.
func leaseFolder(dir *os.File, exclusive bool) (*os.File, error) {
	return dir, lockFile(dir, exclusive)
}

func volumeType(dir string) int64 {
	var info syscall.Statfs_t
	if syscall.Statfs(dir, &info) != nil {
		return 0
	}
	return int64(info.Type)
}

func freeBytes(dir string) (uint64, bool) {
	var info syscall.Statfs_t
	if syscall.Statfs(dir, &info) != nil {
		return 0, false
	}
	return uint64(info.Bavail) * uint64(info.Bsize), true
}

func canWrite(path string) bool {
	const writeAccess = 2
	return syscall.Access(path, writeAccess) == nil
}

func fileNumber(info os.FileInfo) (volume, file uint64) {
	s := info.Sys().(*syscall.Stat_t)
	return uint64(s.Dev), uint64(s.Ino)
}

func notHere(err error) bool {
	return errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENXIO)
}

func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
func closeOnExec(fd int)     { syscall.CloseOnExec(fd) }
func ignoreBrokenPipe()      { signal.Ignore(syscall.SIGPIPE) }
func axisLimit(file *os.File, axis uintptr) (info [6]int32, ok bool) {
	raw, err := file.SyscallConn()
	if err != nil {
		return info, false
	}
	var failed syscall.Errno
	err = raw.Control(func(fd uintptr) {
		_, _, failed = syscall.Syscall(syscall.SYS_IOCTL, fd, 0x80184540+axis, uintptr(unsafe.Pointer(&info)))
	})
	return info, err == nil && failed == 0
}
