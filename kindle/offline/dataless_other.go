//go:build !darwin

package main

import "os"

func dataless(os.FileInfo) bool { return false }

func noteLocked(os.FileInfo) bool { return false }
