package main

import (
	"syscall"
	"unsafe"
)

// A hard exit cannot wait for CommandContext to cancel a pending read.
func getterAttrs() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Pdeathsig: syscall.SIGKILL}
}

func observeClock() stamp {
	const monotonic, boottime = 1, 7
	ms := func(id uintptr) int64 {
		var ts syscall.Timespec
		if _, _, err := syscall.Syscall(syscall.SYS_CLOCK_GETTIME, id, uintptr(unsafe.Pointer(&ts)), 0); err != 0 {
			return -1
		}
		return ts.Nano() / 1e6
	}
	return stamp{ms(boottime), ms(monotonic)}
}

// A closed pipe must stop even a quiet observer. Request no events so only
// error, hangup or invalid descriptor can be reported. Do not write a heartbeat.
func outputClosed() bool {
	pollfd := struct {
		fd              int32
		events, revents int16
	}{fd: 1}
	var zero syscall.Timespec
	_, _, err := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(unsafe.Pointer(&pollfd)), 1, uintptr(unsafe.Pointer(&zero)), 0, 0, 0)
	return pollfd.revents != 0 || err != 0 && err != syscall.EINTR
}
