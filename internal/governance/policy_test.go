package governance

import (
	"net/netip"
	"slices"
	"testing"
)

func TestNetworks(t *testing.T) {
	a, b := netip.MustParseAddr("192.168.10.10"), netip.MustParseAddr("192.168.10.20")
	all := netip.MustParsePrefix("0.0.0.0/0")
	p := Policy{Rules: []Rule{{Start: &a, End: &b, Label: "range", Tier: "deny"}, {Prefix: &all, Label: "lan", Tier: "family_lan"}}, Family: Apps, Members: map[string][]string{"member": {"chores"}}}
	for _, ip := range []netip.Addr{a, b, netip.MustParseAddr("192.168.10.15")} {
		if d := p.Evaluate(ip, "", false, false); d.NetworkLabel != "range" || !d.Blocked {
			t.Fatal(d)
		}
	}
	if d := p.Evaluate(b.Next(), "", false, false); d.NetworkLabel != "lan" || d.Tier != "family_lan" || slices.Contains(d.Allowed, "vitals") {
		t.Fatal(d)
	}
	for _, ip := range []netip.Addr{{}, netip.MustParseAddr("10.42.1.9")} {
		if d := p.Evaluate(ip, "", false, false); !d.Warning || d.Tier != "unknown_guest" || len(d.Allowed) != 0 {
			t.Fatal(d)
		}
	}
	if d := p.Evaluate(b.Next(), "member", true, false); !slices.Equal(d.Allowed, []string{"chores"}) {
		t.Fatal(d)
	}
}
