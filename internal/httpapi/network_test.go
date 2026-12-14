package httpapi

import (
	"context"
	"home-keep/internal/governance"
	"net/http/httptest"
	"net/netip"
	"testing"
)

type familyFixture struct{}

func (familyFixture) Load(context.Context) (governance.Policy, error) {
	prefix := netip.MustParsePrefix("192.0.2.0/24")
	return governance.Policy{Rules: []governance.Rule{{Prefix: &prefix, Tier: "family_lan"}}, Family: governance.Apps[:3], Members: map[string][]string{testAliceID: governance.Apps, testBobID: governance.Apps}}, nil
}
func TestClientIP(t *testing.T) {
	for _, s := range []struct{ peer, xff, real, want string }{
		{"203.0.113.4", "192.168.10.1", "192.168.10.1", "203.0.113.4"},
		{"::ffff:10.42.1.4", "192.168.10.1, 203.0.113.4, 10.42.1.2", "203.0.113.4", "203.0.113.4"},
		{"10.42.1.2", "192.168.10.1", "203.0.113.4", "invalid IP"},
		{"10.42.1.2", "192.168.10.1, bad", "", "invalid IP"},
		{"10.42.1.2", "", "192.168.10.1", "192.168.10.1"},
		{"10.42.1.2", "10.42.2.3", "", "10.42.2.3"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = netip.AddrPortFrom(netip.MustParseAddr(s.peer), 1234).String()
		if s.xff != "" {
			r.Header.Set("X-Forwarded-For", s.xff)
		}
		if s.real != "" {
			r.Header.Set("X-Real-IP", s.real)
		}
		if got := clientIP(r, []netip.Prefix{netip.MustParsePrefix("10.42.0.0/16")}); got.String() != s.want {
			t.Errorf("%v got %v", s, got)
		}
	}
}
