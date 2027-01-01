//go:build !linux

package main

import "syscall"

func getterAttrs() *syscall.SysProcAttr { return nil }

// Only the reader has the two clock sources used by this command.
func observeClock() stamp { return stamp{-1, -1} }
func outputClosed() bool  { return false }
