package main

import (
	"net"
	"syscall"
)

const maxSocketPath = 107 // sun_path holds 108 bytes with its terminator

// peerUser asks the kernel who is connected.
func peerUser(from net.Conn) (uint32, bool) {
	conn, ok := from.(*net.UnixConn)
	if !ok {
		return 0, false
	}
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, false
	}
	var cred *syscall.Ucred
	var failed error
	err = raw.Control(func(fd uintptr) {
		cred, failed = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil || failed != nil {
		return 0, false
	}
	return cred.Uid, true
}
