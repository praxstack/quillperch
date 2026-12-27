package main

import (
	"syscall"
	"unsafe"
)

func readerUptime() int64 {
	const clockBoottime = 7
	var ts syscall.Timespec
	if _, _, err := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, clockBoottime, uintptr(unsafe.Pointer(&ts)), 0); err != 0 {
		return 0
	}
	return ts.Nano() / 1e6
}
