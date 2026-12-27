//go:build !darwin || !cgo

package main

func connectorKey(action, id, value string) (string, error) { return "", errConnect }
