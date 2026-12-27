package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"kindle-desk/panel/internal/store"
)

// On the physical reader only the pairing steps run, and only for its own key.
var readerActions = map[string]bool{"create": true, "enroll": true, "public": true, "inspect": true, "paired": true,
	"peer": true, "addresses": true, "forget": true, "revoke": true}

// A separate, explicitly invoked tool. It has no side effects on a desk.
func linkTool(args []string) error {
	if len(args) == 0 || (readerTarget() && !readerActions[args[0]]) {
		return errPeer
	}
	flags := flag.NewFlagSet("link", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	home := flags.String("home", "", "private identity directory")
	role := flags.String("role", "", "mac or reader")
	public := flags.String("public", "", "peer public certificate")
	expected := flags.String("fingerprint", "", "confirmed peer fingerprint")
	previous := flags.String("previous", "", "expected Bonjour adapter")
	iface := flags.String("bonjour", "", "advertise on one selected interface")
	address := flags.String("address", "", "explicit private IPv4 endpoint")
	save := flags.String("accept-backups", "", "private destination")
	source := flags.String("store", "", "desk folder to back up")
	script := flags.String("adapter", "", "trusted Mac source script")
	busy := flags.Bool("calendar", false, "allow calendar intervals")
	timer := flags.Bool("timer", false, "allow timer observations")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		return errPeer
	}
	switch args[0] {
	case "endpoints":
		for _, address := range hubAddresses() {
			fmt.Println(address)
		}
		return nil
	case "addresses":
		if *role != "reader" || !privateHome(*home) {
			return errPeer
		}
		if *public == "-" {
			data, err := io.ReadAll(io.LimitReader(os.Stdin, 4097))
			if err != nil {
				return errPeer
			}
			return saveAddresses(*home, strings.Fields(string(data)))
		}
		for _, address := range loadAddresses(*home) {
			fmt.Println(address)
		}
		return nil
	case "forget":
		return forgetPeer(*home)
	case "create", "enroll", "public", "inspect", "paired", "peer":
		name := macName
		if *role == "reader" {
			name = readerName
		} else if *role != "mac" {
			return errPeer
		}
		switch args[0] {
		case "paired":
			_, err := loadPeer(*home, name)
			return err
		case "peer":
			p, err := loadPeer(*home, name)
			if err != nil {
				return err
			}
			cert, err := certificate(p.pinned, opposite(name))
			if err != nil {
				return err
			}
			fmt.Println(fingerprint(cert.Raw))
			return nil
		case "inspect", "public":
			if args[0] == "public" && *public != "" {
				return errPeer
			}
			data, err := publicCard(*home, name, *public)
			if err != nil {
				return err
			}
			if args[0] == "public" {
				_, err = os.Stdout.Write(data)
				return err
			}
			if *public != "" {
				name = opposite(name)
			}
			cert, err := certificate(data, name)
			if err != nil {
				return err
			}
			fmt.Println(fingerprint(cert.Raw))
			return nil
		}
		if args[0] == "enroll" && *public == "-" {
			data, err := io.ReadAll(io.LimitReader(os.Stdin, 8193))
			if err != nil || len(data) > 8192 {
				return errPeer
			}
			return enrollCard(*home, name, data, *expected)
		}
		if args[0] == "enroll" {
			return enroll(*home, name, *public, *expected)
		}
		fp, err := createIdentity(*home, name)
		if err == nil {
			fmt.Println(fp)
		}
		return err
	case "network", "change-network":
		editing := args[0] == "change-network"
		if *role != "reader" || (editing && (*previous == "" || *iface == "")) || (!editing && (*previous != "" || *iface != "")) {
			return errPeer
		}
		name, err := senderNetwork(*home, *previous, *iface, localScope)
		if err == syscall.EWOULDBLOCK && !editing {
			fmt.Println("!paused-required")
			return nil
		}
		if err != nil {
			return errPeer
		}
		fmt.Println(name)
		return nil
	case "discover":
		if _, err := loadPeer(*home, readerName); err != nil || localScope(*iface).index == 0 {
			return errPeer
		}
		return exclusive(filepath.Join(*home, "candidate"), []byte("bonjour:"+*iface+"\n"))
	case "revoke":
		if !privateHome(*home) {
			return errPeer
		}
		return exclusive(filepath.Join(*home, "revoked"), []byte("revoked\n"))
	case "serve", "receive":
		p, err := loadPeer(*home, macName)
		if err != nil || (*iface == "" && !localEndpoint(*address)) || (*iface != "" && *address != "") {
			return errPeer
		}
		server := receiver{peer: p, backups: *save, busy: *busy, timer: *timer}
		if *save != "" && (!privateHome(*save) || *home == *save) {
			return errPeer
		}
		if args[0] == "receive" {
			// No external adapter in the GUI. Each session has explicit scopes.
			stat, e := os.Stdin.Stat()
			if e != nil || stat.Mode()&os.ModeNamedPipe == 0 || *iface == "" || (*save == "" && !*timer && !*busy) || *script != "" {
				return errPeer
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			server.feed = nativeFeeds(ctx, cancel, os.Stdin, os.Stdout)
			server.onAvailability = func(ready bool) {
				if ready {
					fmt.Println("ready")
				} else {
					fmt.Println("waiting")
				}
			}
			err := server.advertise(ctx, *iface)
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		if *timer || *busy {
			if !filepath.IsAbs(*script) || filepath.Base(*script) != "peer_feeds.py" {
				return errPeer
			}
			server.feed = feedAdapter(*script)
		}
		if *iface != "" {
			return server.advertise(context.Background(), *iface)
		}
		ln, err := net.Listen("tcp4", *address)
		if err != nil {
			return errPeer
		}
		defer ln.Close()
		return server.server().ServeTLS(ln, "", "")
	case "check", "backup":
		if args[0] == "backup" && !filepath.IsAbs(*source) {
			return errPeer
		}
		p, err := loadPeer(*home, readerName)
		if err != nil {
			return errPeer
		}
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		opts, err := p.sharing(ctx, *address)
		if err != nil {
			return err
		}
		if args[0] == "check" {
			fmt.Println("Paired clock verified.")
			return nil
		}
		if opts == nil || !opts.Backups {
			return errFeedDenied
		}
		db, err := store.Open(*source)
		if err != nil {
			return errPeer
		}
		record, ok := readRecord(db.View())
		if !ok {
			return errPeer
		}
		ack, err := p.upload(ctx, *address, record)
		if err == nil {
			fmt.Println("Backup confirmed for revision", ack.Revision)
		}
		return err
	}
	return errPeer
}

// Lock the stable identity directory, not the candidate inode replaced by rename.
// Active senders hold a shared lease. A configuration change never starts sync.
func networkLease(home string, editing bool) (*os.File, error) {
	if !privateHome(home) {
		return nil, errPeer
	}
	dir, err := os.Open(home)
	if err != nil {
		return nil, errPeer
	}
	mode := syscall.LOCK_SH
	if editing {
		mode = syscall.LOCK_EX
	}
	if err = syscall.Flock(int(dir.Fd()), mode|syscall.LOCK_NB); err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

var adapterName = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9._-]{0,14}$`)

func savedNetwork(path string) (string, error) {
	raw, err := smallFile(path, true)
	name := strings.TrimSuffix(strings.TrimPrefix(string(raw), "bonjour:"), "\n")
	if err != nil || !adapterName.MatchString(name) || string(raw) != "bonjour:"+name+"\n" {
		return "", errPeer
	}
	return name, nil
}

func senderNetwork(home, previous, next string, lookup func(string) scope) (string, error) {
	dir, err := networkLease(home, true)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	p, err := loadPeer(home, readerName)
	if err != nil {
		return "", errPeer
	}
	path := filepath.Join(home, "candidate")
	current, err := savedNetwork(path)
	if err != nil {
		return "", errPeer
	}
	if previous == "" && next == "" {
		return current, nil
	}
	if previous != current || !adapterName.MatchString(next) || lookup(next).index == 0 {
		return "", errPeer
	}
	if current == next {
		return current, nil
	}
	tmp := filepath.Join(home, ".network-"+secret())
	if err = exclusive(tmp, []byte("bonjour:"+next+"\n")); err != nil {
		return "", errPeer
	}
	defer os.Remove(tmp)
	if check, e := savedNetwork(path); e != nil || check != previous || !p.active() {
		return "", errPeer
	}
	if os.Rename(tmp, path) != nil || dir.Sync() != nil {
		return "", errPeer
	}
	saved, e := savedNetwork(path)
	if e != nil || saved != next {
		return "", errPeer
	}
	return saved, nil
}
