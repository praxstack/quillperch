//go:build !darwin || !cgo

package main

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

var keyName = regexp.MustCompile("^[A-Za-z0-9._-]{1,80}$")

// connectorKey keeps a token or a private link in a file that only this user
// can open, beside the pairing key. A Mac uses its Keychain instead.
func connectorKey(action, id, value string) (string, error) {
	if !headlessTarget() || !keyName.MatchString(id) || id[0] == '.' {
		return "", errConnect
	}
	folder := filepath.Join(dataFolder(), "keys")
	file := filepath.Join(folder, id)
	switch action {
	case "get":
		raw, err := os.ReadFile(file)
		if err != nil {
			return "", errConnect
		}
		return string(raw), nil
	case "put":
		if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
			return "", errConnect
		}
		if replaceFile(file, []byte(value)) != nil {
			return "", errConnect
		}
		return "", nil
	case "delete":
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", errConnect
		}
		return "", nil
	}
	return "", errConnect
}
