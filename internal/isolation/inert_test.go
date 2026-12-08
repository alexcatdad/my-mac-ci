package isolation

import (
	"net"
	"slices"
	"testing"
)

func TestInterfaceInert(t *testing.T) {
	cidr := func(s string) net.Addr {
		ip, n, _ := net.ParseCIDR(s)
		n.IP = ip
		return n
	}
	for name, tc := range map[string]struct {
		flags net.Flags
		addrs []net.Addr
		inert bool
	}{
		"down with address":  {0, []net.Addr{cidr("192.168.1.2/24")}, true},
		"up without address": {net.FlagUp, nil, true},
		"up with link-local": {net.FlagUp, []net.Addr{cidr("fe80::1/64")}, true},
		"up with IPv4":       {net.FlagUp, []net.Addr{cidr("192.168.239.1/30")}, false},
		"up with global v6":  {net.FlagUp, []net.Addr{cidr("2001:db8::1/64")}, false},
	} {
		if got := interfaceInert(tc.flags, tc.addrs); got != tc.inert {
			t.Errorf("%s: inert = %v, want %v", name, got, tc.inert)
		}
	}
}

func TestDropInert(t *testing.T) {
	inert := map[string]bool{"en12": true}
	devices := map[string]string{"A": "en12", "B": "en0"}
	keys := []string{
		ifacePrefix + "/en12/IPConfigurationBusy",
		ifacePrefix + "/en12/Link",
		"State:/Network/Service/A",
		"Setup:/Network/Service/A/IPv4",
		ifacePrefix + "/en6/IPv4",
		"State:/Network/Service/B/DNS",
		"State:/Network/Service/unknown",
		"State:/Network/Interface",
		"State:/Network/Global/IPv4",
	}
	want := keys[4:]
	if got := dropInert(keys, inert, devices); !slices.Equal(got, want) {
		t.Fatalf("kept %v, want %v", got, want)
	}
	if got := dropInert(keys, nil, devices); !slices.Equal(got, keys) {
		t.Fatalf("with nothing inert, kept %v, want everything", got)
	}
}
