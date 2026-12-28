package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// On a Mac the app runs the desk. On other computers pixel starts the desk
// helper that came with it, and shows its page in the browser.
const mac = runtime.GOOS == "darwin"

// dataFolder is where the desk server keeps the desk, its pairing and its
// socket. kindle/offline/headless.go has the same rules.
func dataFolder() string {
	home, _ := os.UserHomeDir()
	if mac {
		return filepath.Join(home, "Library", "Application Support", "Pixel Companion Pilot")
	}
	if folder := os.Getenv("QUILLPERCH_DATA"); folder != "" {
		return folder
	}
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LocalAppData"); filepath.IsAbs(local) {
			return filepath.Join(local, "Quillperch")
		}
		return filepath.Join(home, "AppData", "Local", "Quillperch")
	}
	if data := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(data) {
		return filepath.Join(data, "quillperch")
	}
	return filepath.Join(home, ".local", "share", "quillperch")
}

// here words a message for the computer that shows it.
func here(message string) string {
	if mac {
		return message
	}
	return strings.NewReplacer(
		"This Mac", "This computer", "this Mac", "this computer", "their Mac", "their computer",
		"Open the Mac app and follow its recovery screen.", "Keep the desk folder as it is and restore a backup. docs/LINUX.md explains how.",
		"A person needs to open the Mac app and answer Check clock.", "A person needs to run pixel open and answer Check clock.",
		"Check free space and the Mac app, then try again.", "Check free space, then try again.",
		"The Mac app", "The desk helper", "the Mac app", "the desk helper", "The app", "The helper", "the app", "the helper",
		"macOS", "this computer",
	).Replace(message)
}

func (p *problem) here() *problem {
	local := *p
	local.Message, local.Hint = here(p.Message), here(p.Hint)
	return &local
}

// show opens a file or a page with the program the person chose for it.
func show(target string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		return openMac(target)
	case "windows":
		return exec.CommandContext(ctx, "rundll32", "url.dll,FileProtocolHandler", target).Run()
	}
	return exec.CommandContext(ctx, "xdg-open", target).Run()
}

// startHelper runs the desk server beside this tool, unless one is running.
// It goes on after this command ends.
func (x *tool) startHelper() error {
	if x.macRuns() {
		return nil
	}
	helper := macHelper()
	if _, err := os.Stat(helper); err != nil {
		return err
	}
	folder := dataFolder()
	// The service keeps the folder it was set up with, which can be another one.
	if text, err := unit(helper, dataFolder()); runtime.GOOS == "linux" && err == nil {
		if set, err := os.ReadFile(unitPath()); err == nil && string(set) == text && systemd("start", unitName) == nil {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(folder), 0755); err != nil {
		return err
	}
	if err := os.Mkdir(folder, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	// The helper refuses such a folder too, but only after the log was emptied.
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() || !private(info) {
		return refused("The folder "+folder+" is open to other accounts, or is a link.", "Close it with: chmod 700 \""+folder+"\"")
	}
	// A new file each time. The old one can be a link from when others had access.
	path := filepath.Join(folder, "helper.log")
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	log, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(helper, "-headless")
	cmd.Stdout, cmd.Stderr = log, log
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

// page asks the helper for a page and shows it.
func (x *tool) page() (*answer, error) {
	var reply struct{ URL string }
	if err := x.client.json("POST", "/page", nil, 10*time.Second, &reply); err != nil {
		return nil, err
	}
	if !strings.HasPrefix(reply.URL, "http://127.0.0.1:") {
		return nil, internal("The helper sent an address this tool does not open.")
	}
	if show(reply.URL) != nil {
		// A server or a phone shell has no browser. The person can use one there.
		return &answer{map[string]any{"open": false, "url": reply.URL}, "No browser could be opened. Open this address in one on this computer. It works once, for 5 minutes:\n" + reply.URL}, nil
	}
	return &answer{map[string]any{"open": true}, "Your desk is open in the browser."}, nil
}

const unitName = "quillperch.service"

func systemd(args ...string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "systemctl", append([]string{"--user", "--quiet"}, args...)...).Run()
}

func unitPath() string {
	folder, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(folder, "systemd", "user", unitName)
}

// unit is the service that keeps the helper running after login.
func unit(helper, data string) (string, error) {
	quote := func(s string) (string, error) {
		if strings.ContainsAny(s, "\n\r") {
			return "", usage("The path of the helper has a line break in it. Move it first.")
		}
		return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%", "$", "$$").Replace(s) + `"`, nil
	}
	path, err := quote(helper)
	if err != nil {
		return "", err
	}
	text := "[Unit]\nDescription=Quillperch desk and Kindle sync\nStartLimitIntervalSec=300\nStartLimitBurst=5\n\n[Service]\nExecStart=" + path + " -headless\n"
	if data != "" {
		if data, err = quote("QUILLPERCH_DATA=" + data); err != nil {
			return "", err
		}
		text += "Environment=" + strings.ReplaceAll(data, "$$", "$") + "\n"
	}
	return text + "Restart=on-failure\nRestartSec=5\nUMask=0077\nNoNewPrivileges=yes\n\n[Install]\nWantedBy=default.target\n", nil
}

// loginService is pixel login on Linux.
func (x *tool) loginService(action string) (*answer, error) {
	if runtime.GOOS != "linux" {
		return nil, refused("pixel login works on a Mac and on Linux.", "docs/LINUX.md shows how to start the helper when you sign in to Windows.")
	}
	path := unitPath()
	on := func() bool { return systemd("is-enabled", unitName) == nil }
	fail := refused("systemd could not change the login setting.", "docs/LINUX.md shows how to start the helper another way.")
	switch action {
	case "on":
		helper := macHelper()
		if _, err := os.Stat(helper); err != nil {
			return nil, noHelper()
		}
		text, err := unit(helper, dataFolder())
		if err != nil {
			return nil, err
		}
		if os.MkdirAll(filepath.Dir(path), 0755) != nil || os.WriteFile(path, []byte(text), 0644) != nil {
			return nil, refused("Could not write "+path+".", "")
		}
		if systemd("daemon-reload") != nil || systemd("enable", unitName) != nil || !on() {
			os.Remove(path)
			return nil, fail
		}
		if !x.macRuns() && systemd("start", unitName) != nil {
			return nil, refused("The helper is set to start when you log in, but it did not start now.", "Read the reason with: journalctl --user -u quillperch")
		}
	case "off":
		if _, err := os.Lstat(path); err == nil && (systemd("disable", unitName) != nil || os.Remove(path) != nil || systemd("daemon-reload") != nil) {
			return nil, fail
		}
	}
	if on() {
		return &answer{map[string]any{"login": "on"}, "The Quillperch helper starts when you log in."}, nil
	}
	return &answer{map[string]any{"login": "off"}, "The Quillperch helper does not start when you log in."}, nil
}

func noHelper() error {
	return &problem{exitDown, "not_installed", "The desk helper was not found.", "Keep desk-server in the same folder as pixel, then try again."}
}
