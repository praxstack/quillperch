//go:build !darwin || !cgo

package main

import "context"

const bonjourAvailable = false

func publishService(uint32, string, string) (func(), <-chan struct{}, error) {
	return nil, nil, errPeer
}
func browseServices(context.Context, uint32, func(string, string)) {}
