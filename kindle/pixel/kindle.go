package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type kindle struct {
	Host     string   `json:"host"`
	MAC      string   `json:"mac,omitempty"`
	Options  []string `json:"options,omitempty"`
	Identity string   `json:"identity,omitempty"`
}

var destination = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*@[a-zA-Z0-9][a-zA-Z0-9_.:-]*$`)

// Allow connection settings, never executable directives such as ProxyCommand,
// LocalCommand or Include. Check again when reading the saved file.
func (k kindle) check() error {
	if !destination.MatchString(k.Host) || strings.ContainsAny(k.Identity, "\x00\n\r") || strings.HasPrefix(k.Identity, "-") {
		return usage("Give a Kindle destination as user@host and a valid identity path.")
	}
	for _, option := range k.Options {
		key, value, ok := strings.Cut(strings.TrimSpace(option), "=")
		if !ok {
			key, value, _ = strings.Cut(strings.TrimSpace(option), " ")
		}
		value = strings.TrimSpace(value)
		if value == "" || strings.ContainsAny(option, "\x00\n\r") {
			return usage("Write each SSH option as name=value.")
		}
		switch strings.ToLower(strings.TrimSpace(key)) {
		case "stricthostkeychecking", "batchmode":
			if !strings.EqualFold(value, "yes") {
				return usage("SSH host key checking and batch mode must stay on.")
			}
		case "port", "hostkeyalgorithms", "pubkeyacceptedalgorithms", "pubkeyacceptedkeytypes",
			"kexalgorithms", "ciphers", "macs", "identitiesonly", "identityfile", "userknownhostsfile",
			"hostkeyalias", "connecttimeout", "ipqos", "addressfamily", "loglevel", "preferredauthentications",
			"pubkeyauthentication", "serveraliveinterval", "serveralivecountmax":
		default:
			return usage("That SSH option is not supported for Kindle connections.")
		}
	}
	return nil
}

func (k kindle) flags() []string {
	args := []string{"-o", "StrictHostKeyChecking=yes", "-o", "BatchMode=yes", "-o", "ClearAllForwardings=yes", "-o", "ControlPath=none", "-o", "RequestTTY=no"}
	for _, o := range k.Options {
		args = append(args, "-o", o)
	}
	if k.Identity != "" {
		args = append(args, "-i", k.Identity)
	}
	// SSH keeps the first value, so a limit the person chose wins. Three
	// addresses may be tried, and each used to wait the full 15 seconds.
	return append(args, "-o", "ConnectTimeout=8")
}

func (x *tool) connectionFile() string {
	return filepath.Join(filepath.Dir(x.client.path), "kindle.json")
}

func cmdConnect(x *tool, pos []string, _ map[string]string) (*answer, error) {
	if x.agent {
		return nil, usage("Ask the person first. They can run this in Terminal: pixel kindle connect")
	}
	if len(pos) == 0 || len(pos)%2 == 0 {
		return nil, usage("Use: pixel kindle connect user@host [-o OPTION]... [-i IDENTITY]")
	}
	k := kindle{Host: pos[0]}
	for i := 1; i < len(pos); i += 2 {
		switch pos[i] {
		case "-o":
			k.Options = append(k.Options, pos[i+1])
		case "-i":
			if k.Identity != "" || pos[i+1] == "" {
				return nil, usage("Give one identity file with -i.")
			}
			var err error
			k.Identity, err = filepath.Abs(pos[i+1])
			if err != nil {
				return nil, usage("Cannot resolve the SSH identity path.")
			}
		default:
			return nil, usage("Use -o for an SSH option or -i for an identity file.")
		}
	}
	if err := k.check(); err != nil {
		return nil, err
	}
	if len(encode(k)) > 16384 {
		return nil, usage("The SSH settings are too long.")
	}
	if err := x.verify(&k, ""); err != nil {
		return nil, err
	}
	if err := x.saveConnection(k); err != nil {
		return nil, err
	}
	return &answer{map[string]any{"host": k.Host}, "Connected to " + k.Host + "."}, nil
}

func (x *tool) saveConnection(k kindle) error {
	data := encode(k)
	if len(data) > 16384 {
		return usage("The SSH settings are too long.")
	}
	path := x.connectionFile()
	dir := filepath.Dir(path)
	failure := &problem{exitUnsaved, "unsaved", "Could not save the connection in the private Mac support folder.", ""}
	if privateDir(dir) != nil {
		return failure
	}
	f, err := os.CreateTemp(dir, ".kindle-")
	if err != nil {
		return failure
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if f.Close() != nil || err != nil || os.Rename(f.Name(), path) != nil {
		return failure
	}
	return nil
}

func (x *tool) savedConnection() (kindle, error) {
	var k kindle
	file := x.connectionFile()
	info, err := os.Lstat(file)
	if err == nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() <= 16384 {
		if data, err := os.ReadFile(file); err == nil && json.Unmarshal(data, &k) == nil && k.check() == nil {
			return k, nil
		}
	}
	return k, refused("Set up a trusted connection with pixel kindle connect user@host.", "")
}

type sshOutput struct{ data []byte }

func (o *sshOutput) Write(p []byte) (int, error) {
	o.data = append(o.data, p[:min(len(p), cap(o.data)-len(o.data))]...)
	return len(p), nil
}

func kindleTimeout(script string) time.Duration {
	switch script {
	case openReader, homeReader:
		// Home, startup, crash cleanup and one fresh launch can take 92 seconds.
		return 105 * time.Second
	case backupDevice, installDevice:
		return 5 * time.Minute
	case closeReader, doctorDevice:
		// The report checks every file of the package twice.
		return 60 * time.Second
	}
	return 15 * time.Second
}

func (k kindle) run(script string) ([]byte, error) {
	return k.stream(script, nil)
}

// Let os/exec own both pipes so WaitDelay also bounds a child that keeps
// one open. Neither a noisy host nor a broken framebuffer can fill memory.
func (k kindle) stream(script string, input []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), kindleTimeout(script))
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", append(k.flags(), "--", k.Host, script)...)
	cmd.WaitDelay = time.Second
	if input != nil {
		cmd.Stdin = bytes.NewReader(input)
	}
	limitBytes := 16 << 10
	if script == readScreen {
		limitBytes = 1 << 20
	}
	out := sshOutput{make([]byte, 0, limitBytes)}
	diagnostics := sshOutput{make([]byte, 0, 8192)}
	cmd.Stdout, cmd.Stderr = &out, &diagnostics
	err := cmd.Run()
	if cmd.ProcessState == nil {
		return nil, internal("Could not start SSH.")
	}
	if ctx.Err() != nil {
		return nil, &problem{exitDown, "unreachable", "The Kindle did not answer in time.", ""}
	}
	if len(out.data) == limitBytes {
		return nil, internal("The Kindle sent an invalid reply.")
	}
	if err == nil {
		return out.data, nil
	}
	switch cmd.ProcessState.ExitCode() {
	case 10:
		return nil, refused("The Kindle is asleep.", "Wake it with: pixel kindle wake")
	case 11:
		return nil, refused("Something else is open on the Kindle. Go to its Home screen first.", "To open the desk from there: pixel kindle open --home")
	case 12:
		return nil, refused("The Kindle desk did not finish closing or release the sleep override.", "")
	case 13:
		return nil, refused("The Kindle desk did not finish opening.", "")
	case 14:
		return nil, refused("The Kindle reported an unsupported screen size, stride or depth.", "")
	case 15:
		return nil, refused("The desk is already open on the Kindle.", "Close it with: pixel kindle close")
	case 16:
		return nil, refused("The desk keeps the Kindle awake.", "Close it with: pixel kindle close")
	case 17:
		return nil, refused("The Kindle did not go to sleep.", "")
	case 18:
		return nil, refused("The Kindle did not wake.", "Press its power button once.")
	case 19:
		return nil, refused("There is not enough free space on the Kindle for a backup.", "Free some space and try again.")
	case 20:
		return nil, refused("Two desk folders were found. Both were kept.", "Back up both folders before choosing which desk to keep.")
	case 255:
		msg := strings.ToLower(string(diagnostics.data))
		if strings.Contains(msg, "host key") || strings.Contains(msg, "host identification") {
			return nil, errHostKey
		}
		if strings.Contains(msg, "connection refused") {
			return nil, errSSHOff
		}
		if strings.Contains(msg, "permission denied") {
			return nil, errSSHKey
		}
		return nil, &problem{exitDown, "unreachable", "Could not reach the Kindle over SSH.", ""}
	}
	return nil, refused("The Kindle could not complete the requested operation.", "")
}

func kindleCommand(action string) func(*tool, []string, map[string]string) (*answer, error) {
	return func(x *tool, pos []string, opt map[string]string) (*answer, error) {
		if err := count(pos, 0, 0, "kindle "+action); err != nil {
			return nil, err
		}
		if x.agent && (action == "pair" || action == "unpair") {
			return nil, usage("Ask the person first. They can run this in Terminal: pixel kindle " + action)
		}
		k, err := x.connection()
		if err != nil {
			return nil, err
		}
		switch action {
		case "status":
			return k.status(x.client)
		case "pair", "unpair":
			return x.pair(k, action)
		case "wake":
			_, err = k.run(wakeReader)
			return &answer{map[string]any{"awake": true}, "The Kindle is awake."}, err
		case "sleep":
			_, err = k.run(sleepReader)
			return &answer{map[string]any{"awake": false}, "The Kindle is asleep."}, err
		case "open":
			script := openReader
			if _, home := opt["home"]; home {
				script = homeReader
			}
			_, err = k.run(script)
			return &answer{map[string]any{"deskOpen": true}, "The Kindle desk is open."}, err
		default:
			_, err = k.run(closeReader)
			return &answer{map[string]any{"deskOpen": false}, "The Kindle desk is closed."}, err
		}
	}
}

func (k kindle) status(mac *client) (*answer, error) {
	data, err := k.run(readerStatus)
	if err != nil {
		return nil, err
	}
	lines := strings.SplitN(string(data), "\n", 6)
	if len(lines) != 6 || lines[0] == "" || lines[1] == "" {
		return nil, internal("The Kindle sent an incomplete status.")
	}
	page, saved, _ := strings.Cut(lines[5], "\n")
	var health struct {
		Build     string
		First     bool
		SyncState string
	}
	healthOK := json.Unmarshal([]byte(page), &health) == nil
	if !healthOK || !versionPattern.MatchString(health.Build) {
		health.Build = "unknown"
	}
	awake, front, open := lines[0] == "active", lines[1], lines[2] == "1"
	// Keep paired as the file check. Neither a file nor a ready page proves sync works.
	pairing, words := "none", "no pairing on file"
	switch lines[4] {
	case "1":
		pairing, words = "onFile", "pairing on file"
	case "pending":
		pairing, words = "pending", "pairing unfinished"
	}
	v := map[string]any{"reachable": true, "awake": awake, "activeApp": front, "deskOpen": open, "paired": pairing != "none", "version": health.Build, "battery": nil, "pairing": pairing}
	battery := "unknown"
	if n, e := strconv.Atoi(lines[3]); e == nil && n >= 0 && n <= 100 {
		v["battery"] = n
		battery = lines[3] + "%"
	}
	label := func(b bool, yes, no string) string {
		if b {
			return yes
		}
		return no
	}
	line := fmt.Sprintf("Kindle reachable, %s, %s in front, desk %s (version %s), battery %s, %s.",
		label(awake, "awake", "asleep"), oneLine(front), label(open, "open", "closed"), health.Build, battery, words)
	if healthOK && health.First {
		v["first"] = true
		line += " The Kindle is showing “Start a new desk”."
	}
	// The Mac may be closed or paired with a different Kindle.
	var s status
	v["macSync"] = "unknown"
	if mac.json("GET", "/status", nil, 2*time.Second, &s) == nil && macSyncWords[s.Peer.State] != "" {
		v["macSync"] = s.Peer.State
		line += " " + macSyncWords[s.Peer.State]
	} else {
		line += " Mac sync status unknown."
	}
	// Older builds and a recovery page do not say this.
	v["kindleSync"] = "unknown"
	live := healthOK && kindleSyncWords[health.SyncState] != ""
	if live {
		v["kindleSync"] = health.SyncState
		line += " " + kindleSyncWords[health.SyncState]
	}
	// A saved sync error can survive a successful sync. Other problems have
	// nothing to do with it. Only show known categories.
	var report struct{ Error string }
	v["savedError"] = ""
	if json.Unmarshal([]byte(saved), &report) == nil && savedIssues[report.Error] != "" {
		v["savedError"] = report.Error
		synced := live || v["macSync"] == "connected"
		if !synced || report.Error == "storage" || report.Error == "display" || report.Error == "lost" {
			line += " The Kindle previously reported " + savedIssues[report.Error] + "."
		}
	}
	return &answer{v, line}, nil
}

var macSyncWords = map[string]string{
	"off":       "Sync is off on the Mac.",
	"connected": "The Mac reports a connection.",
	"away":      "The Mac reports the Kindle is away.",
	"pair":      "The Mac cannot use its pairing.",
	"clock":     "The Mac reports that the clocks disagree.",
	"copy":      "The Mac reports that one desk could not save.",
	"update":    "The Mac reports that the desks need an update.",
	"deaf":      "The Mac cannot listen for the Kindle.",
}

var kindleSyncWords = map[string]string{
	"off":       "Sync is off on the Kindle.",
	"connected": "The Kindle reports a connection.",
	"away":      "The Kindle reports the Mac is away.",
	"pair":      "The Kindle refuses the pairing. Check that the date is right on both. If it is, unpair and pair them again.",
	"clock":     "The Kindle reports that the clocks disagree.",
	"copy":      "The Kindle reports that one desk could not save.",
	"update":    "The Kindle reports that the desks need an update.",
	"timer":     "The Kindle shares everything except the timer. Update Quillperch on the Mac.",
	"captures":  "The Kindle reports that the thought lists are full.",
}

var savedIssues = map[string]string{
	"away":    "the Mac was away",
	"pair":    "it could not use its pairing",
	"clock":   "the clocks disagreed",
	"copy":    "one desk could not save",
	"update":  "the desks needed an update",
	"timer":   "a timer issue",
	"storage": "a storage issue",
	"display": "a display issue",
	"lost":    "a missing desk",
}
