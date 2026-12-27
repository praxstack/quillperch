package main

import (
	"context"
	"net"
	"net/netip"
	"sort"
	"strings"
	"time"
)

func hint(network netip.Prefix, ip string) string {
	a, e := netip.ParseAddr(ip)
	if e != nil || !a.Is4() || !a.IsPrivate() || !network.Contains(a) || network.Bits() > 30 || a == network.Masked().Addr() || !network.Contains(a.Next()) {
		return ""
	}
	return netip.AddrPortFrom(a, 9443).String()
}

type scope struct {
	index   uint32
	network netip.Prefix
}

func localScope(name string) scope {
	if !bonjourAvailable || name == "" {
		return scope{}
	}
	i, e := net.InterfaceByName(name)
	if e != nil || i.Flags&net.FlagUp == 0 || i.Flags&net.FlagMulticast == 0 || i.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return scope{}
	}
	addresses, e := i.Addrs()
	if e != nil {
		return scope{}
	}
	for _, a := range addresses {
		p, e := netip.ParsePrefix(a.String())
		if e == nil && hint(p, p.Addr().String()) != "" {
			return scope{uint32(i.Index), p}
		}
	}
	return scope{}
}

// Only an explicit operator-selected interface is eligible. Never fall back to
// listening on all addresses, even while Wi-Fi is rejoining after sleep.
func (s *receiver) advertise(ctx context.Context, iface string) error {
	if !bonjourAvailable || iface == "" {
		return errPeer
	}
	return s.followAddress(ctx, func() scope { return localScope(iface) }, net.Listen, 3*time.Second)
}
func (s *receiver) followAddress(ctx context.Context, lookup func() scope, listen func(string, string) (net.Listener, error), period time.Duration) error {
	var bound scope
	var stop func()
	defer func() {
		if stop != nil {
			stop()
		}
	}()
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	var ended, unpublished <-chan struct{}
	reported := false
	for s.peer.active() && ctx.Err() == nil {
		current := lookup()
		if current != bound && stop != nil {
			stop()
			stop = nil
			ended = nil
			unpublished = nil
			bound = scope{}
		}
		if current.index != 0 && stop == nil {
			ip := current.network.Addr().String()
			addr := hint(current.network, ip)
			if addr == "" {
				return errPeer
			}
			ln, e := listen("tcp4", addr)
			if e == nil {
				withdraw, lost, err := publishService(current.index, "desk-"+secret()[:16], ip)
				if err != nil {
					ln.Close()
					return err
				}
				server := s.server()
				done := make(chan struct{})
				go func() { defer close(done); server.ServeTLS(ln, "", "") }()
				stop = func() { server.Close(); withdraw(); <-done }
				ended = done
				unpublished = lost
				bound = current
			}
		}
		if s.onAvailability != nil && reported != (stop != nil) {
			reported = stop != nil
			s.onAvailability(reported)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ended:
			return errPeer
		case <-unpublished:
			if s.onAvailability != nil {
				s.onAvailability(false)
				reported = false
			}
			stop()
			stop = nil
			ended = nil
			unpublished = nil
			bound = scope{}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		case <-ticker.C:
		}
	}
	// Told to stop between checks: a normal end, not a lost peer.
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return errPeer
}

type discovery struct {
	lease      context.Context
	iface      string
	scope      scope
	cancel     context.CancelFunc
	expiry     *time.Timer
	candidates map[string]string
	rejected   map[string]bool
	attempts   map[string]time.Time
	verified   string
	manual     bool
}

func (d *delivery) clearBrowse() {
	b := &d.browse
	if b.cancel != nil {
		b.cancel()
	}
	if b.expiry != nil {
		b.expiry.Stop()
	}
	*b = discovery{}
}
func (d *delivery) candidate(manual bool) string {
	d.state.AdapterOffline = false
	data, err := smallFile(d.endpointFile, true)
	addr := strings.TrimSpace(string(data))
	if err != nil || !strings.HasPrefix(addr, "bonjour:") {
		d.clearBrowse()
		if err != nil || !localEndpoint(addr) {
			return ""
		}
		return addr
	}
	iface := strings.TrimPrefix(addr, "bonjour:")
	current := d.lookup(iface)
	b := &d.browse
	if current != b.scope || iface != b.iface || manual {
		d.clearBrowse()
		d.state.Timer = nil
		d.state.Busy = nil
		d.lastEndpoint = ""
	}
	if current.index == 0 {
		d.state.AdapterOffline = true
		return ""
	}
	if b.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		*b = discovery{iface: iface, scope: current, cancel: cancel, candidates: map[string]string{}, attempts: map[string]time.Time{}, rejected: d.blocked, manual: manual}
		ttl := 13 * time.Second
		if manual {
			ttl = 5 * time.Second
		}
		b.expiry = time.AfterFunc(ttl, cancel)
		go func() {
			browseServices(ctx, current.index, func(name, ip string) {
				d.mu.Lock()
				defer d.mu.Unlock()
				if ctx.Err() != nil || !d.client.active() {
					return
				}
				if ip == "" {
					delete(b.candidates, name)
					return
				}
				a := hint(current.network, ip)
				if a == "" || b.rejected[a] || len(b.candidates) >= 16 || len(b.attempts) >= 64 && b.attempts[a].IsZero() {
					return
				}
				// A fresh registration can reuse the same DHCP address. Refresh
				// both feeds even if the previous service was in backoff.
				if b.candidates[name] != a && d.lastEndpoint == a && !d.state.Running {
					d.lastEndpoint = ""
				}
				b.candidates[name] = a
				if b.manual && d.lookup(iface) == current {
					d.state.Running = false
					b.manual = false
					d.launch(true, a)
					cancel()
				}
			})
			d.mu.Lock()
			defer d.mu.Unlock()
			if b.lease == ctx {
				if b.manual {
					d.state.Running = false
					d.state.Unavailable = true
				}
				d.clearBrowse()
			}
		}()
		b.lease = ctx
		return ""
	}
	if b.lease.Err() != nil {
		return ""
	}
	b.expiry.Reset(13 * time.Second)
	return b.choose()
}
func (b *discovery) choose() string {
	var list []string
	for _, addr := range b.candidates {
		if b.rejected[addr] {
			continue
		}
		if addr == b.verified {
			return addr
		}
		list = append(list, addr)
	}
	sort.Strings(list)
	best := ""
	for _, a := range list {
		if best == "" || b.attempts[a].Before(b.attempts[best]) {
			best = a
		}
	}
	return best
}
