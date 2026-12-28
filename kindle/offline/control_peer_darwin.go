package main

import (
	"net"
	"syscall"
	"unsafe"
)

const maxSocketPath = 103 // sun_path holds 104 bytes with its terminator

// peerUser asks the kernel who is connected: getsockopt(SOL_LOCAL,
// LOCAL_PEERCRED) into struct xucred. The standard library has no wrapper.
func peerUser(from net.Conn) (uint32, bool) {
	conn, ok := from.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	var cred struct {
		Version, UID uint32
		Count        int16
		Groups       [16]uint32
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	size := uint32(unsafe.Sizeof(cred))
	var failed syscall.Errno
	err = raw.Control(func(fd uintptr) {
		_, _, failed = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, 0, 1, uintptr(unsafe.Pointer(&cred)), uintptr(unsafe.Pointer(&size)), 0)
	})
	return cred.UID, err == nil && failed == 0 && cred.Version == 0 && size >= 8
}

// pageUser is asked only without the Mac app.
func pageUser(string, string) (uint32, bool) { return 0, false }
