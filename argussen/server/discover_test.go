package main

import (
	"net/netip"
	"testing"
)

// The search without a range covers the /22 around the machine, also when its own network is smaller or bigger.
func TestDefaultSearchIsA22(t *testing.T) {
	for own, want := range map[string]string{"192.168.8.20/23": "192.168.8.0/22", "10.1.9.5/24": "10.1.8.0/22", "10.0.5.9/8": "10.0.4.0/22"} {
		got := defaultNets([]netip.Prefix{netip.MustParsePrefix(own), netip.MustParsePrefix(own)}) // the same twice is searched once
		if len(got) != 1 || got[0].String() != want {
			t.Errorf("%s: %v, want %s", own, got, want)
		}
	}
	if a := searchRange(netip.MustParsePrefix("192.168.8.0/22")); len(a) != 1022 {
		t.Errorf("a /22 gave %d addresses", len(a))
	}
	if a := searchRange(netip.MustParsePrefix("192.168.1.0/24")); len(a) != 254 {
		t.Errorf("a typed /24 gave %d addresses", len(a))
	}
}

func TestDockerIface(t *testing.T) {
	for name, want := range map[string]bool{"docker0": true, "br-50de2409d80e": true, "veth63341f6": true, "hassio": true, "eth0": false, "br-lan": false, "br0": false, "vmbr0": false} {
		if dockerIface.MatchString(name) != want {
			t.Errorf("%s: %v", name, !want)
		}
	}
}
