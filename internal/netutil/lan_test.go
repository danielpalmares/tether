package netutil

import (
	"net"
	"testing"
)

func TestPickLANAddressPrefersHomeRangeOnPhysicalInterface(t *testing.T) {
	got := PickLANAddress([]Candidate{
		{Interface: "NordLynx", IP: net.ParseIP("10.5.0.2")},
		{Interface: "vEthernet (WSL)", IP: net.ParseIP("172.20.0.1")},
		{Interface: "Ethernet", IP: net.ParseIP("10.0.0.7")},
		{Interface: "Wi-Fi", IP: net.ParseIP("192.168.29.16")},
	})
	if got != "192.168.29.16" {
		t.Fatalf("got %q, want the 192.168 Wi-Fi address", got)
	}
}

func TestPickLANAddressSkipsVPNEvenWhenItIsTheOnlyPrivateRange(t *testing.T) {
	got := PickLANAddress([]Candidate{
		{Interface: "WireGuard Tunnel", IP: net.ParseIP("192.168.100.2")},
		{Interface: "Ethernet", IP: net.ParseIP("10.1.1.20")},
	})
	if got != "10.1.1.20" {
		t.Fatalf("got %q, want the physical 10.x address", got)
	}
}

func TestPickLANAddressIgnoresPublicLinkLocalAndIPv6(t *testing.T) {
	got := PickLANAddress([]Candidate{
		{Interface: "Ethernet", IP: net.ParseIP("8.8.4.4")},
		{Interface: "Ethernet", IP: net.ParseIP("169.254.10.1")},
		{Interface: "Ethernet", IP: net.ParseIP("fd00::1")},
	})
	if got != "" {
		t.Fatalf("got %q, want no candidate", got)
	}
}

func TestIsVirtualInterface(t *testing.T) {
	for name, want := range map[string]bool{
		"Wi-Fi":                      false,
		"Ethernet 2":                 false,
		"Tailscale":                  true,
		"VirtualBox Host-Only":       true,
		"vEthernet (Default Switch)": true,
	} {
		if got := IsVirtualInterface(name); got != want {
			t.Errorf("IsVirtualInterface(%q) = %v, want %v", name, got, want)
		}
	}
}
