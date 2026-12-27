package main

import (
	"net"
	"net/netip"
	"slices"
	"testing"
)

func TestNeighborsOnTwoLinks(t *testing.T) {
	text := "? (192.168.7.4) at 8:a:0:0:0:1 on en4 ifscope [ethernet]\n" +
		"? (192.168.7.6) at 2:0:0:0:0:1 on en0 ifscope [ethernet]\n" +
		"? (192.168.7.6) at 2:0:0:0:0:2 on en4 ifscope [ethernet]\n" +
		"? (192.168.7.8) at 2:0:0:0:0:3 on en7 ifscope [ethernet]\n"
	got := joinARP(text, []string{"en0", "en4"})
	if len(got) != 1 || got["192.168.7.4"] != "08:0a:00:00:00:01" {
		t.Fatal(got)
	}
}

func TestLinksThatShareTheNetwork(t *testing.T) {
	up := net.FlagUp | net.FlagBroadcast
	links := []net.Interface{{Name: "en0", Flags: up}, {Name: "en4", Flags: up}, {Name: "en5", Flags: up}, {Name: "en6", Flags: net.FlagBroadcast}, {Name: "en7", Flags: up}}
	own := map[string]string{"en0": "192.168.7.5/24", "en4": "192.168.7.9/24", "en5": "10.0.0.2/24", "en6": "192.168.7.6/24", "en7": "192.168.7.4/24"}
	got := sharing(netip.MustParseAddr("192.168.7.4"), links, func(link net.Interface) []net.Addr {
		ip, network, _ := net.ParseCIDR(own[link.Name])
		return []net.Addr{&net.IPNet{IP: ip, Mask: network.Mask}}
	})
	if !slices.Equal(got, []string{"en0", "en4"}) {
		t.Fatal(got)
	}
}
