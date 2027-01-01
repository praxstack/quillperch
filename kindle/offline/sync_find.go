package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"math/rand/v2"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"kindle-desk/panel/internal/store"
)

// How the reader finds the Mac. It dials every address it was given at pairing
// or told by the Mac since, then asks the local network for the Mac's name.
// Whoever answers must still present the pinned certificate.
const hubPort = "9444"
const maxAddresses = 8

var localName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,62}\.local$`)

func validAddress(address string) bool {
	name, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	return localEndpoint(address) || (localName.MatchString(name) && localEndpoint("127.0.0.1:"+port))
}

func loadAddresses(home string) []string {
	raw, err := smallFile(filepath.Join(home, "addresses"), true)
	if err != nil {
		return nil
	}
	return cleanAddresses(strings.Fields(string(raw)))
}

func cleanAddresses(list []string) []string {
	var kept []string
	seen := map[string]bool{}
	for _, address := range list {
		if validAddress(address) && !seen[address] && len(kept) < maxAddresses {
			seen[address] = true
			kept = append(kept, address)
		}
	}
	return kept
}

func saveAddresses(home string, list []string) error {
	clean := cleanAddresses(list)
	if len(clean) == 0 || len(clean) != len(list) || !privateHome(home) {
		return errPeer
	}
	return replaceFile(filepath.Join(home, "addresses"), []byte(strings.Join(clean, "\n")+"\n"))
}

// replaceFile swaps in a complete, synced file or leaves the old one.
func replaceFile(path string, data []byte) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".new-")
	if err != nil {
		return errSave
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err != nil || closeErr != nil || store.Rename(f.Name(), path) != nil {
		return errSave
	}
	// Until the folder is synced, a power cut can bring the old file back.
	d, err := os.Open(dir)
	if err != nil || errors.Join(syncFolder(d), d.Close()) != nil {
		return errSave
	}
	return nil
}

// onlyCopies reports whether a private folder holds nothing but the desks kept
// before a first meeting.
func onlyCopies(home string) bool {
	entries, err := os.ReadDir(home)
	return err == nil && privateHome(home) && !slices.ContainsFunc(entries, func(entry os.DirEntry) bool {
		return !strings.HasPrefix(entry.Name(), "before-") || !strings.HasSuffix(entry.Name(), ".json") || !entry.Type().IsRegular()
	})
}

// forgetPeer removes an identity made here. It deletes only files this program
// writes, and the key first. Desks kept before a first meeting stay. Anything
// unknown stays too and is reported.
func forgetPeer(home string) error {
	if _, err := os.Lstat(home); os.IsNotExist(err) && keyPlace(home) {
		return nil
	}
	if !privateHome(home) {
		return errPeer
	}
	names := []string{"identity.key", "peer.pem", "public.pem", "addresses", "reader-ip", "revoked"}
	entries, err := os.ReadDir(home)
	if err != nil {
		return errPeer
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".new-") {
			names = append(names, entry.Name())
		}
	}
	for _, name := range names {
		if err := os.Remove(filepath.Join(home, name)); err != nil && !os.IsNotExist(err) {
			return errPeer
		}
	}
	if filepath.Base(home) == "Sync" {
		path := filepath.Join(filepath.Dir(home), "reader-ip")
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return errPeer
		}
	}
	if os.Remove(home) != nil && !onlyCopies(home) {
		return errPeer
	}
	return nil
}

// hubAddresses lists where the reader can reach this Mac: the private IPv4
// address of each ordinary network interface.
func hubAddresses() []string {
	var list []string
	for _, link := range ownLinks() {
		list = append(list, net.JoinHostPort(link.Addr().String(), hubPort))
	}
	return cleanAddresses(list)
}

// reach races TLS handshakes and returns the first host with the pinned
// certificate. Names are asked for only when no known address answers.
func (p *peer) reach(ctx context.Context, addresses []string) (*tls.Conn, string, error) {
	var direct, names []string
	for _, address := range addresses {
		if localEndpoint(address) {
			direct = append(direct, address)
		} else if validAddress(address) {
			names = append(names, address)
		}
	}
	if conn, at, err := p.race(ctx, direct); err == nil {
		return conn, at, nil
	}
	var found []string
	for _, address := range names {
		name, port, _ := net.SplitHostPort(address)
		for _, ip := range askName(ctx, name, "224.0.0.251:5353") {
			if at := net.JoinHostPort(ip, port); localEndpoint(at) {
				found = append(found, at)
			}
		}
	}
	if conn, at, err := p.race(ctx, cleanAddresses(found)); err == nil {
		return conn, at, nil
	}
	// The reader's own firewall drops an answer to a multicast question, since
	// it comes from an address the reader never wrote to. Ask each one directly.
	around := nearby(ownLinks())
	last, now := p.asked.Load(), time.Now().UnixMilli()
	if len(names) == 0 || len(around) == 0 || ctx.Err() != nil ||
		(now >= last && now-last < askEvery.Milliseconds()) || !p.asked.CompareAndSwap(last, now) {
		return nil, "", errPeer
	}
	found = nil
	went := false
	for _, address := range names {
		name, port, _ := net.SplitHostPort(address)
		ips, sent := askNames(ctx, name, around, 6*time.Second)
		went = went || sent
		for _, ip := range ips {
			if at := net.JoinHostPort(ip, port); localEndpoint(at) {
				found = append(found, at)
			}
		}
	}
	conn, at, err := p.race(ctx, cleanAddresses(found))
	if !went {
		p.asked.CompareAndSwap(now, last)
	} else if err != nil && ctx.Err() != nil {
		// An edit cut it short. Ask again soon, but not after every edit.
		p.asked.CompareAndSwap(now, now-(askEvery-askSoon).Milliseconds())
	}
	return conn, at, err
}

// askEvery limits the questions to the whole network while the Mac is away.
// Waking up or joining another network allows a new one at once.
const askEvery = 2 * time.Minute
const askSoon = 15 * time.Second

// ownLinks lists this device's own address and network on each ordinary link.
var ownLinks = func() []netip.Prefix {
	interfaces, _ := net.Interfaces()
	var list []netip.Prefix
	for _, i := range interfaces {
		if i.Flags&net.FlagUp == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addresses, _ := i.Addrs()
		for _, a := range addresses {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && p.Addr().IsPrivate() {
				list = append(list, p)
			}
		}
	}
	return list
}

// nearby lists the name service of every other address on these networks. Of a
// network larger than 256 it lists only the block this device is in.
var nearby = func(links []netip.Prefix) []string {
	skip := map[netip.Addr]bool{}
	for _, link := range links {
		skip[link.Addr()] = true
	}
	var list []string
	for _, link := range links {
		block := netip.PrefixFrom(link.Addr(), max(link.Bits(), 24)).Masked()
		// The first and the last address of a network belong to no device.
		for next := block.Addr().Next(); block.Contains(next.Next()); next = next.Next() {
			if !skip[next] {
				skip[next] = true
				list = append(list, net.JoinHostPort(next.String(), "5353"))
			}
		}
	}
	return list
}

func (p *peer) race(ctx context.Context, addresses []string) (*tls.Conn, string, error) {
	type result struct {
		conn *tls.Conn
		at   string
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	results := make(chan result, len(addresses))
	for _, address := range addresses {
		go func(address string) {
			raw, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp4", address)
			if err != nil {
				results <- result{}
				return
			}
			conn := tls.Client(raw, p.config.Clone())
			if conn.HandshakeContext(ctx) != nil {
				raw.Close()
				conn = nil
			}
			results <- result{conn, address}
		}(address)
	}
	for i := range addresses {
		if first := <-results; first.conn != nil {
			go func(left int) {
				for ; left > 0; left-- {
					if late := <-results; late.conn != nil {
						late.conn.Close()
					}
				}
			}(len(addresses) - i - 1)
			return first.conn, first.at, nil
		}
	}
	return nil, "", errPeer
}

// askName sends one multicast DNS question from an ordinary port, so the
// answer comes straight back. The reader has no resolver that knows .local.
func askName(ctx context.Context, name, group string) []string {
	found, _ := askNames(ctx, name, []string{group}, 1500*time.Millisecond)
	return found
}

// askNames asks every target and also reports whether a question went out. With
// several targets it hears more than one answer, since any device can reply.
func askNames(ctx context.Context, name string, targets []string, limit time.Duration) ([]string, bool) {
	if !localName.MatchString(name) || ctx.Err() != nil {
		return nil, false
	}
	conn, err := net.ListenUDP("udp4", nil)
	if err != nil {
		return nil, false
	}
	defer conn.Close()
	defer context.AfterFunc(ctx, func() { conn.Close() })()
	id := uint16(rand.Uint32())
	question := binary.BigEndian.AppendUint16(nil, id)
	question = append(question, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0)
	for _, label := range strings.Split(name, ".") {
		question = append(append(question, byte(len(label))), label...)
	}
	question = append(question, 0, 0, 1, 0, 1)
	_ = conn.SetReadDeadline(time.Now().Add(limit))
	// Listen while asking. Looking up absent devices can hold up the sending for
	// seconds, long after the Mac has answered.
	var sent atomic.Bool
	go func() {
		for _, address := range targets {
			target, err := netip.ParseAddrPort(address)
			if err != nil {
				continue
			}
			// One address that cannot be written to must not stop the others.
			if _, err = conn.WriteToUDPAddrPort(question, target); err == nil {
				sent.Store(true)
			} else if errors.Is(err, net.ErrClosed) {
				return
			}
			if len(targets) > 1 {
				time.Sleep(time.Millisecond)
			}
		}
		if !sent.Load() {
			conn.Close() // nothing can answer
		}
	}()
	var found []string
	reply := make([]byte, 1500)
	for len(found) < maxAddresses {
		n, _, err := conn.ReadFromUDP(reply)
		if err != nil {
			break
		}
		if n <= 12 || binary.BigEndian.Uint16(reply) != id {
			continue
		}
		for _, ip := range answers(reply[:n], name) {
			if !slices.Contains(found, ip) {
				found = append(found, ip)
			}
		}
		if len(found) > 0 && len(targets) == 1 {
			break
		}
		if len(found) > 0 {
			if soon := 500 * time.Millisecond; limit > soon {
				limit = soon
				_ = conn.SetReadDeadline(time.Now().Add(soon))
			}
		}
	}
	return found, sent.Load()
}

func answers(packet []byte, name string) []string {
	// Returns the name at an offset and the offset after it.
	read := func(at int) (string, int) {
		var labels []string
		after := -1
		for hops := 0; hops < 32 && at < len(packet); hops++ {
			size := int(packet[at])
			switch {
			case size == 0:
				if after < 0 {
					after = at + 1
				}
				return strings.Join(labels, "."), after
			case size&0xC0 == 0xC0:
				if at+1 >= len(packet) {
					return "", -1
				}
				if after < 0 {
					after = at + 2
				}
				at = (size&0x3F)<<8 | int(packet[at+1])
			case size > 63 || at+1+size > len(packet):
				return "", -1
			default:
				labels = append(labels, string(packet[at+1:at+1+size]))
				at += 1 + size
			}
		}
		return "", -1
	}
	if len(packet) < 12 || packet[2]&0x80 == 0 {
		return nil
	}
	at := 12
	for n := binary.BigEndian.Uint16(packet[4:]); n > 0; n-- {
		if _, at = read(at); at < 0 || at+4 > len(packet) {
			return nil
		}
		at += 4
	}
	var found []string
	total := int(binary.BigEndian.Uint16(packet[6:])) + int(binary.BigEndian.Uint16(packet[8:])) + int(binary.BigEndian.Uint16(packet[10:]))
	for ; total > 0; total-- {
		owner, next := read(at)
		if next < 0 || next+10 > len(packet) {
			break
		}
		size := int(binary.BigEndian.Uint16(packet[next+8:]))
		data := next + 10
		if data+size > len(packet) {
			break
		}
		if size == 4 && bytes.Equal(packet[next:next+2], []byte{0, 1}) && strings.EqualFold(owner, name) {
			found = append(found, netip.AddrFrom4([4]byte(packet[data:data+4])).String())
		}
		at = data + size
	}
	return found
}
