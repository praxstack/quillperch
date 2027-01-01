package main

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func (k kindle) address() string { _, host, _ := strings.Cut(k.Host, "@"); return host }

func parseARP(text, device string) map[string]string {
	table := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		f := strings.Fields(line)
		if len(f) < 6 || f[2] != "at" || f[4] != "on" || f[5] != device {
			continue
		}
		ip := strings.Trim(f[1], "()")
		// macOS omits leading zeroes in each octet.
		octets := strings.Split(f[3], ":")
		if len(octets) != 6 {
			continue
		}
		for i, v := range octets {
			if len(v) == 1 {
				octets[i] = "0" + v
			}
		}
		hw, err := net.ParseMAC(strings.Join(octets, ":"))
		if err == nil && len(hw) == 6 && hw[0]&1 == 0 && hw.String() != "00:00:00:00:00:00" {
			table[ip] = hw.String()
		}
	}
	return table
}

var readerNeighbors = neighbors

// Read the system cache only. Missing entries do not decide identity.
func neighbors(host string) map[string]string {
	target, err := netip.ParseAddr(host)
	if err != nil || !target.Is4() || !target.IsPrivate() {
		return nil
	}
	links, err := net.Interfaces()
	if err != nil {
		return nil
	}
	devices := sharing(target, links, func(link net.Interface) []net.Addr { list, _ := link.Addrs(); return list })
	if len(devices) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if runtime.GOOS == "linux" {
		data, _ := os.ReadFile("/proc/net/arp")
		return joinARP(linuxARP(string(data)), devices)
	}
	data, _ := exec.CommandContext(ctx, "/usr/sbin/arp", "-an").Output()
	return joinARP(string(data), devices)
}

// linuxARP rewrites the kernel's table in the words of the Mac's arp command.
// Flag 0x2 marks an entry that was answered.
func linuxARP(table string) string {
	var out strings.Builder
	for _, row := range strings.Split(table, "\n") {
		f := strings.Fields(row)
		if len(f) != 6 {
			continue
		}
		if flags, err := strconv.ParseUint(strings.TrimPrefix(f[2], "0x"), 16, 16); err == nil && flags&2 != 0 {
			out.WriteString("? (" + f[0] + ") at " + f[3] + " on " + f[5] + " ifscope [ethernet]\n")
		}
	}
	return out.String()
}

// sharing names every link on the target's network. Wi-Fi and a cable can share
// one, and either may know the reader.
func sharing(target netip.Addr, links []net.Interface, addresses func(net.Interface) []net.Addr) []string {
	var devices []string
	for _, link := range links {
		if link.Flags&net.FlagUp == 0 || link.Flags&net.FlagBroadcast == 0 {
			continue
		}
		for _, a := range addresses(link) {
			if local, err := netip.ParsePrefix(a.String()); err == nil && local.Contains(target) && local.Addr() != target {
				devices = append(devices, link.Name)
				break
			}
		}
	}
	return devices
}

// joinARP leaves out an address that two links disagree about.
func joinARP(text string, devices []string) map[string]string {
	table := make(map[string]string)
	split := map[string]bool{}
	for _, device := range devices {
		for ip, mac := range parseARP(text, device) {
			if old, ok := table[ip]; ok && old != mac {
				split[ip] = true
			}
			table[ip] = mac
		}
	}
	for ip := range split {
		delete(table, ip)
	}
	return table
}

func (k kindle) alias() string {
	host := k.address()
	for _, option := range k.Options {
		fields := strings.Fields(strings.ReplaceAll(option, "=", " "))
		if len(fields) == 2 && strings.EqualFold(fields[0], "Port") && fields[1] != "22" {
			if port, e := strconv.ParseUint(fields[1], 10, 16); e == nil {
				return "[" + host + "]:" + strconv.Itoa(int(port))
			}
		}
	}
	return host
}

func (k kindle) cachedAddress() string {
	host := k.address()
	if k.MAC == "" {
		return ""
	}
	table := readerNeighbors(host)
	if table[host] == k.MAC {
		return ""
	}
	prior, err := netip.ParseAddr(host)
	if err != nil || !prior.Is4() || !prior.IsPrivate() {
		return ""
	}
	subnet := netip.PrefixFrom(prior, 24)
	next := ""
	for ip, mac := range table {
		addr, e := netip.ParseAddr(ip)
		if e == nil && subnet.Contains(addr) && mac == k.MAC {
			if next != "" {
				return ""
			}
			next = ip
		}
	}
	return next
}

func (x *tool) addressFile() string {
	return filepath.Join(filepath.Dir(x.client.path), "reader-ip")
}

func (x *tool) syncAddress() string {
	path := x.addressFile()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || !private(info) || info.Size() > 15 {
		return ""
	}
	data, err := os.ReadFile(path)
	ip, parse := netip.ParseAddr(string(data))
	if err != nil || parse != nil || !ip.Is4() || !ip.IsPrivate() {
		return ""
	}
	return ip.String()
}

var (
	errHostKey = refused("SSH could not verify the Kindle host key.", "")
	errSSHOff  = &problem{exitDown, "ssh_off", "The Kindle's last address refuses SSH.", "If the Kindle is on, turn on SSH over Wi-Fi in its SSH app, then try again. The desk syncs without it."}
	errSSHKey  = refused("The Kindle does not accept this Mac's SSH key.", "Add the key on the Kindle again, then try again. The desk syncs without it.")
)

// Check only with a harmless command. Never repeat the requested action.
func (x *tool) verify(k *kindle, hint string) error {
	host := k.address()
	order := []string{hint, k.cachedAddress(), host}
	if _, err := netip.ParseAddr(host); err != nil {
		// Only the saved name selects its SSH configuration.
		order = []string{host, hint}
	}
	var savedErr, spoke error
	seen := map[string]bool{"": true}
	for _, next := range order {
		if seen[next] {
			continue
		}
		seen[next] = true
		candidate := *k
		if next != host {
			if !hasAlias(k.Options) {
				candidate.Options = append(k.Options, "HostKeyAlias="+k.alias())
			}
			user, _, _ := strings.Cut(k.Host, "@")
			candidate.Host = user + "@" + next
		}
		if _, err := candidate.run("true"); err != nil {
			if next == hint && err == errHostKey && x.syncAddress() == hint {
				_ = os.Remove(x.addressFile())
			}
			if next == host {
				savedErr = err
			}
			// The desk itself syncs from the hint, so that is this Kindle.
			if spoke == nil && (next == hint || next == host) && (err == errSSHOff || err == errSSHKey) {
				spoke = err
			}
			continue
		}
		if mac := readerNeighbors(next)[next]; mac != "" {
			candidate.MAC = mac
		}
		*k = candidate
		return nil
	}
	if spoke != nil {
		return spoke
	}
	var failure *problem
	if savedErr != nil && (!errors.As(savedErr, &failure) || failure.Exit != exitDown) {
		return savedErr
	}
	return &problem{exitDown, "unreachable", "The Kindle did not answer. It may be asleep or off Wi-Fi. A paired Kindle is found again when it next syncs.", ""}
}

func hasAlias(options []string) bool {
	for _, o := range options {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(o)), "hostkeyalias") {
			return true
		}
	}
	return false
}

func (x *tool) connection() (kindle, error) {
	k, err := x.savedConnection()
	if err != nil {
		return k, err
	}
	hint := x.syncAddress()
	if ip, e := netip.ParseAddr(k.address()); hint == "" && k.MAC == "" && (e != nil || !ip.Is4() || !ip.IsPrivate()) {
		return k, nil
	}
	host, mac := k.Host, k.MAC
	if err = x.verify(&k, hint); err == nil && (k.Host != host || k.MAC != mac) {
		err = x.saveConnection(k)
	}
	return k, err
}
