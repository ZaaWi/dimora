package sensors

import (
	"fmt"
	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/governance"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestVisibility(t *testing.T) {
	family := auth.Caller{Decision: governance.Decision{Tier: "family_lan"}}
	member := auth.Caller{User: &auth.Principal{ID: "a"}, Decision: governance.Decision{Tier: "authenticated_member"}}
	admin := auth.Caller{User: &auth.Principal{IsAdmin: true}}
	s := Source{Enabled: true, Visibility: "admin_only"}
	if s.visible(member) || s.visible(family) || !s.visible(admin) {
		t.Fatal("private feed leaked")
	}
	s.Visibility = "specific_users"
	s.Users = []string{"b"}
	if s.visible(member) || s.visible(family) {
		t.Fatal("unlisted caller")
	}
	s.Users = []string{"a"}
	if !s.visible(member) {
		t.Fatal("listed member")
	}
	s.Visibility = "family_lan"
	if !s.visible(member) || !s.visible(family) || s.visible(auth.Caller{}) {
		t.Fatal("family")
	}
	s.Enabled = false
	if s.visible(admin) {
		t.Fatal("disabled")
	}
}
func TestBlockedDial(t *testing.T) {
	for _, host := range []string{"127.1.2.3", "169.254.169.254", "10.42.0.1", "10.43.255.255", "[::1]", "[::ffff:127.0.0.1]", "[fe80::1]"} {
		if _, err := dial(t.Context(), "tcp", host+":80"); err != blocked || validURL("http://"+host) {
			t.Fatal(host)
		}
	}
	if client.CheckRedirect(&http.Request{}, nil) == nil || validURL("file:///etc") || !validURL("https://192.168.10.5/sensor") {
		t.Fatal("URL policy")
	}
}

func TestNormalizedHistory(t *testing.T) {
	now := time.Now().Unix()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"status":"success","data":{"resultType":"matrix","result":[{"values":[[%d,"21.5"],[%d,18],[1,13],[1,"NaN"]]}]}}`, now-20, now-30)
	}))
	defer server.Close()
	u, _ := url.Parse(server.URL)
	h := Hub{Climate: botany.NewClimateClient(u, nil)}
	s := Source{Adapter: "pimix_metric", Config: Config{Metric: "sensor_weight_kg"}, Stale: 60}
	pts, err := h.history(t.Context(), s, 86400, "avg")
	if err != nil || len(pts) != 2 || pts[0].Value != 18 {
		t.Fatal(pts, err)
	}
	r := h.Read(t.Context(), s)
	if r.Status != "live" || r.Value == nil || *r.Value != 21.5 {
		t.Fatal(r)
	}
}
