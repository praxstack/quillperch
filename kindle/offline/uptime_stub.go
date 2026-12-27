//go:build !linux && (!darwin || !cgo)

package main

// The Mac bundle always enables cgo. On unsupported builds fall back to
// the conservative Go clock check instead of trusting wall time alone.
func readerUptime() int64 { return 0 }
