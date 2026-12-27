package main

import (
	"os"
	"syscall"
)

func dataless(info os.FileInfo) bool {
	const sfDataless = 0x40000000
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Flags&sfDataless != 0
}

func noteLocked(info os.FileInfo) bool {
	const immutable = 0x2 | 0x20000 // UF_IMMUTABLE | SF_IMMUTABLE
	return info.Sys().(*syscall.Stat_t).Flags&immutable != 0
}
