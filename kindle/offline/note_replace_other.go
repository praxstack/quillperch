//go:build !darwin || !cgo

package main

import (
	"os"
	"syscall"
)

func canSwap(string) bool                     { return false }
func swapNotes(string, string) error          { return syscall.ENOTSUP }
func copyNoteMetadata(string, *os.File) error { return nil }

func removeNoteTemp(path string) error { return os.Remove(path) }
func moveNote(a, b string) error {
	if err := os.Link(a, b); err != nil {
		return err
	}
	return os.Remove(a)
}

func probeNote(string, string) error { return nil }
func prepareLeftover(string) error   { return nil }
