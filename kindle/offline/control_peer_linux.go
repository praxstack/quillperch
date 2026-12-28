package main

import (
	"bufio"
	"encoding/hex"
	"net"
	"net/netip"
	"os"
	"slices"
	"strconv"
	"strings"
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

// pageUser asks the kernel whose program is at the other end of a connection on
// this computer. The address of a page passes through the browser's arguments,
// where other accounts can see it before it is used.
func pageUser(from, to string) (uint32, bool) {
	a, err := netip.ParseAddrPort(from)
	b, err2 := netip.ParseAddrPort(to)
	if err != nil || err2 != nil {
		return 0, false
	}
	for file, write := range map[string]func(netip.AddrPort) string{"/proc/net/tcp": kernelAddress, "/proc/net/tcp6": func(p netip.AddrPort) string {
		return "0000000000000000FFFF0000" + kernelAddress(p)
	}} {
		f, err := os.Open(file)
		if err != nil {
			continue
		}
		// Columns: number, own address, other address, state, two of queues
		// and timers, retries, user.
		for lines := bufio.NewScanner(f); lines.Scan(); {
			row := strings.Fields(lines.Text())
			if len(row) > 7 && row[1] == write(a) && row[2] == write(b) {
				f.Close()
				user, err := strconv.ParseUint(row[7], 10, 32)
				return uint32(user), err == nil
			}
		}
		f.Close()
	}
	return 0, false
}

// kernelAddress writes 127.0.0.1:80 as 0100007F:0050.
func kernelAddress(p netip.AddrPort) string {
	ip := p.Addr().Unmap().AsSlice()
	slices.Reverse(ip)
	port := p.Port()
	return strings.ToUpper(hex.EncodeToString(ip) + ":" + hex.EncodeToString([]byte{byte(port >> 8), byte(port)}))
}
