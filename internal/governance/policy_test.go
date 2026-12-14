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

func TestTierOverrides(t *testing.T) {
	prefix := netip.MustParsePrefix("192.0.2.0/24")
	p := Policy{Guest: "login_only", GuestApps: []string{"botany", "vitals", "admin"}, Family: []string{"inventory", "cassetto"}, Rules: []Rule{{Prefix: &prefix, Tier: "family_lan"}}}
	for ip, want := range map[string][]string{"192.0.2.1": {"inventory"}, "203.0.113.1": {"botany"}, "10.42.0.12": {}} {
		if d := p.Evaluate(netip.MustParseAddr(ip), "", false, false); d.Blocked || !slices.Equal(d.Allowed, want) {
			t.Fatal(d)
		}
	}
	p.Guest = "deny_all"
	ip := netip.MustParseAddr("203.0.113.1")
	if d := p.Evaluate(ip, "", false, false); !d.Blocked || len(d.Allowed) != 0 {
		t.Fatal(d)
	}
	if d := p.Evaluate(ip, "id", true, true); d.Blocked || len(d.Allowed) != 6 {
		t.Fatal(d)
	}
}
