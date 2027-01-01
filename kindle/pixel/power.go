package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func cmdLight(x *tool, pos []string, _ map[string]string) (*answer, error) {
	bad := usage("Use pixel kindle light show or a number from 0 to 24.")
	if len(pos) != 1 {
		return nil, bad
	}
	script := ""
	if pos[0] != "show" {
		n, err := strconv.Atoi(pos[0])
		if err != nil || n < 0 || n > 24 || strconv.Itoa(n) != pos[0] {
			return nil, bad
		}
		script = "lipc-set-prop com.lab126.powerd flIntensity " + strconv.Itoa(n) + " || exit 1\n"
	}
	k, err := x.connection()
	if err != nil {
		return nil, err
	}
	data, err := k.run(script + "lipc-get-prop com.lab126.powerd flIntensity")
	if err != nil {
		return nil, err
	}
	value := strings.TrimSpace(string(data))
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > 24 || pos[0] != "show" && pos[0] != value {
		return nil, refused("The Kindle could not confirm the light level.", "")
	}
	return &answer{map[string]any{"light": n}, "The Kindle light is at " + value + "."}, nil
}

// Run the installed bundle's login control before AppKit starts a window.
// SMAppService.mainApp must run with the app's identity, not the CLI's.
func cmdLogin(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if len(pos) != 1 || pos[0] != "on" && pos[0] != "off" && pos[0] != "status" {
		return nil, usage("Use pixel login on, off or status.")
	}
	if !mac {
		return x.loginService(pos[0])
	}
	home, _ := os.UserHomeDir()
	for _, dir := range []string{filepath.Join(home, "Applications"), "/Applications"} {
		exe := filepath.Join(dir, "Quillperch.app", "Contents", "MacOS", "PixelCompanion")
		if _, err := os.Stat(exe); err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		data, err := exec.CommandContext(ctx, exe, "--pixel-login", pos[0]).Output()
		state := strings.TrimSpace(string(data))
		message := map[string]string{
			"on":          "Quillperch opens when you log in.",
			"off":         "Quillperch stays closed when you log in.",
			"approval":    "Allow Quillperch in Login Items in System Settings.",
			"install":     "Move Quillperch to Applications first.",
			"unsupported": "Open at login needs macOS 13 or later.",
			"unavailable": "Check Login Items in System Settings.",
		}[state]
		if err != nil || message == "" {
			return nil, refused("The login setting could not be confirmed.", "Check Login Items in System Settings.")
		}
		if pos[0] != "status" && pos[0] != state && !(pos[0] == "on" && state == "approval") {
			return nil, refused(message, "")
		}
		return &answer{map[string]any{"login": state}, message}, nil
	}
	return nil, refused("Move Quillperch to Applications first.", "")
}
