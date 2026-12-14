package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"home-keep/internal/admin"
	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/cassetto"
	"home-keep/internal/chores"
	"home-keep/internal/db"
	"home-keep/internal/governance"
	"home-keep/internal/inventory"
	"home-keep/internal/sensors"
	"home-keep/internal/vitals"
	"net/url"
)

func TestPortalAccounts(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL is unset")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	pool := migrationTestPool(t, ctx, dsn)
	if err := db.Migrate(ctx, pool, nil); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	t.Setenv("CASSETTO_DATA_DIR", dir)
	vault, err := cassetto.New(ctx, pool, "")
	if err != nil {
		t.Fatal(err)
	}
	store, err := auth.NewStore(pool, "integration secret")
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.Register(ctx, "owner", "owner password")
	if err != nil {
		t.Fatal(err)
	}
	if created, err := store.EnsureAdmin(ctx, "owner", "different password"); err != nil || created {
		t.Fatal("bootstrap promotion", err)
	}
	upstream, _ := url.Parse("http://127.0.0.1:1")
	hub := &sensors.Hub{DB: pool, Climate: botany.NewClimateClient(upstream, nil)}
	control := admin.New(pool, vault.RemoveWorkspace)
	control.Hub = hub
	router := New(Options{DB: pool, Cassetto: vault, Sensors: hub, Policy: &governance.Cache{DB: pool}, PublicHost: "home-keep.pi", Admin: control}, auth.NewHandler(store, true), botany.NewHandler(nil, nil), inventory.NewHandler(nil), chores.NewHandler(nil), vitals.NewHandler(nil))
	const users = "/api/v1/admin/users"
	const login = "/api/v1/auth/login"
	const me = "/api/v1/auth/me"
	const operator = `{"username":"operator","password":"test password"}`
	call := func(method, path, token, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		res := apiRequest(router, method, path, token, body)
		if res.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, res.Code, want)
		}
		if strings.Contains(res.Body.String(), "password_hash") || strings.Contains(res.Body.String(), "token") {
			t.Fatal("exposed credential")
		}
		return res
	}
	call("POST", "/api/v1/auth/register", "", operator, 403)
	call("GET", users, "", "", 401)
	call("POST", users, owner.Token, `{"username":"BAD","password":"test password"}`, 400)
	self := users + "/" + strings.ToUpper(owner.Workspace.UserID)
	call("PATCH", self, owner.Token, `{"disabled":true}`, 409)
	call("PATCH", self, owner.Token, `{"is_admin":false}`, 409)
	call("DELETE", self, owner.Token, "", 409)
	var created struct{ ID string }
	if err := json.Unmarshal(call("POST", users, owner.Token, operator, 201).Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	path := users + "/" + created.ID
	signIn := func() string {
		c := call("POST", login, "", operator, 200).Result().Cookies()[0]
		if !c.HttpOnly || c.Value == "" {
			t.Fatal("missing session cookie")
		}
		return c.Value
	}
	t.Run("session metadata and scoped revocation", func(t *testing.T) {
		other := signIn()
		req := httptest.NewRequest("POST", "http://home-keep.pi"+login, strings.NewReader(operator))
		req.RemoteAddr = "192.168.10.112:1234"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Forwarded-For", "203.0.113.10")
		req.Header.Set("User-Agent", strings.Repeat("é", 300))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("login returned %d", rec.Code)
		}
		token := rec.Result().Cookies()[0].Value
		var members []struct {
			ID       string
			Sessions []struct {
				ID      string    `json:"session_id"`
				IP      string    `json:"client_ip"`
				Agent   string    `json:"user_agent"`
				Created time.Time `json:"created_at"`
				Seen    time.Time `json:"last_seen_at"`
				Current bool      `json:"is_current"`
			}
		}
		data := call("GET", users, owner.Token, "", 200).Body
		if strings.Contains(data.String(), token) || strings.Contains(rec.Body.String(), token) {
			t.Fatal("credential in response")
		}
		if err := json.Unmarshal(data.Bytes(), &members); err != nil {
			t.Fatal(err)
		}
		var id string
		var seen time.Time
		current := 0
		for _, m := range members {
			for _, s := range m.Sessions {
				if s.Current {
					current++
					if m.ID != owner.Workspace.UserID {
						t.Fatal("wrong current session")
					}
				}
				if m.ID == created.ID && s.IP == "192.168.10.112" {
					if s.Agent != strings.Repeat("é", 256) || s.Created.IsZero() || s.Seen.IsZero() {
						t.Fatal("incorrect login metadata")
					}
					id, seen = s.ID, s.Seen
				}
			}
		}
		if current != 1 || id == "" {
			t.Fatal("missing current or target session")
		}
		resolve := func(ip string) time.Time {
			t.Helper()
			r := httptest.NewRequest("GET", "http://home-keep.pi"+me, nil)
			r.RemoteAddr = ip + ":1234"
			r.Header.Set("Authorization", "Bearer "+token)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code != 200 || strings.Contains(w.Body.String(), id) {
				t.Fatal("unexpected identity response")
			}
			var updated time.Time
			if err := pool.QueryRow(ctx, "SELECT last_seen_at FROM sessions WHERE id=$1 AND client_ip=$2", id, ip).Scan(&updated); err != nil {
				t.Fatal(err)
			}
			return updated
		}
		if !resolve("192.168.10.112").Equal(seen) {
			t.Fatal("unnecessary activity update")
		}
		if _, err := pool.Exec(ctx, "UPDATE sessions SET last_seen_at=now()-interval '3 minutes' WHERE id=$1", id); err != nil {
			t.Fatal(err)
		}
		updated := resolve("192.168.10.112")
		if !updated.After(seen) || !resolve("192.168.10.113").After(updated) {
			t.Fatal("missing activity update")
		}
		suffix := "/sessions/" + id
		call("DELETE", path+suffix, other, "", 403)
		call("DELETE", self+suffix, owner.Token, "", 404)
		call("DELETE", path+suffix, owner.Token, "", 204)
		call("DELETE", path+suffix, owner.Token, "", 404)
		call("GET", me, token, "", 401)
		call("GET", me, other, "", 200)
		var count int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM admin_audit_log WHERE action='user.revoke_session' AND detail='Revoked session from 192.168.10.113 for @operator'").Scan(&count); err != nil || count != 1 {
			t.Fatal("incorrect revocation audit", err)
		}
		call("DELETE", "/api/v1/auth/session", other, "", 204)
	})
	a, b := signIn(), signIn()
	call("GET", users, a, "", 403)
	const base = "/api/v1/admin/"
	const sources = "/api/v1/botany/sensors"
	call("GET", sources, "", "", 403)
	call("GET", sources, a, "", 200)
	call("GET", base+"settings", owner.Token, "", 200)
	call("PUT", base+"permissions/"+created.ID, owner.Token, `{"allowed_apps":["botany"]}`, 200)
	call("GET", "/api/v1/chores/tasks", a, "", 403)
	call("GET", "/api/v1/chores/count", a, "", 403)
	call("GET", "/api/v1/botany/count", a, "", 200)
	if strings.TrimSpace(call("GET", sources, a, "", 200).Body.String()) != "[]" {
		t.Fatal("private sources exposed")
	}
	call("POST", base+"rules", owner.Token, `{"label":"test","kind":"cidr","cidr":"192.0.2.0/24"}`, 200)
	if !strings.Contains(call("GET", me, "", "", 200).Body.String(), "family_lan") {
		t.Fatal("rule not loaded")
	}
	call("POST", base+"rules", owner.Token, `{"label":"blocked","tier":"deny","kind":"range","range_start":"192.0.2.1","range_end":"192.0.2.10"}`, 200)
	call("POST", login, "", operator, 403)
	call("PUT", base+"policy", owner.Token, `{"unknown_guest_mode":"login_only","unknown_guest_apps":["botany"],"family_lan_default_apps":[],"new_member_default_apps":[]}`, 200)
	var settings struct{ Rules []struct{ ID string } }
	json.Unmarshal(call("GET", base+"settings", owner.Token, "", 200).Body.Bytes(), &settings)
	call("PUT", base+"rules/order", owner.Token, `{"ids":["`+settings.Rules[1].ID+`","`+settings.Rules[0].ID+`"]}`, 200)
	call("GET", me, "", "", 200)
	for _, rule := range settings.Rules {
		call("DELETE", base+"rules/"+rule.ID, owner.Token, "", 200)
	}
	if !strings.Contains(call("GET", me, "", "", 200).Body.String(), `"allowed_apps":["botany"]`) {
		t.Fatal("guest preset")
	}
	call("PUT", base+"policy", owner.Token, `{"unknown_guest_mode":"deny_all","unknown_guest_apps":["botany"],"family_lan_default_apps":[],"new_member_default_apps":[]}`, 200)
	call("GET", me, "", "", 403)
	call("PUT", base+"policy", owner.Token, `{"unknown_guest_mode":"login_only","unknown_guest_apps":[],"family_lan_default_apps":[],"new_member_default_apps":[]}`, 200)
	for _, route := range []string{"media/ticket", "zip/ticket"} {
		call("GET", "/api/v1/cassetto/"+route, a, "", 403)
	}
	var g struct{ ID string }
	json.Unmarshal(call("POST", base+"groups", owner.Token, `{"name":"Operators","user_ids":["`+created.ID+`"]}`, 200).Body.Bytes(), &g)
	group := base + "groups/" + g.ID
	call("PUT", group+"/permissions", owner.Token, `{"allowed_apps":["inventory","botany"]}`, 200)
	if !strings.Contains(call("GET", me, a, "", 200).Body.String(), `"allowed_apps":["botany","inventory"]`) {
		t.Fatal("group union")
	}
	var loc string
	if err := pool.QueryRow(ctx, `INSERT INTO inventory_locations(workspace_id,name,kind) VALUES ($1,'Storage','room') RETURNING id`, auth.HomeWorkspaceID).Scan(&loc); err != nil {
		t.Fatal(err)
	}
	inv := `{"slug":"storage","label":"Storage","room":"Zone","adapter":"pimix_state","config":{"field":"ldr.analog"},"linked_module":"inventory","linked_location_id":"` + loc + `","visibility":"specific_users","group_ids":["` + g.ID + `"]}`
	var feed struct{ ID string }
	json.Unmarshal(call("POST", base+"sensors", owner.Token, inv, 200).Body.Bytes(), &feed)
	shared := func(url, token string, want int) string {
		req := httptest.NewRequest("GET", "http://home-keep.pi"+url, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("X-Workspace", "home")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != want {
			t.Fatalf("%s got %d %s", url, out.Code, out.Body)
		}
		return strings.TrimSpace(out.Body.String())
	}
	overview := "/api/v1/inventory/sensors"
	history := "/api/v1/sensors/sources/" + feed.ID + "/history?range=24h"
	if !strings.Contains(shared(overview, a, 200), "Storage") || !strings.Contains(shared("/api/v1/inventory/locations/"+loc+"/sensors", a, 200), feed.ID) || shared(sources, a, 200) != "[]" || strings.TrimSpace(call("GET", overview, a, "", 200).Body.String()) != "[]" {
		t.Fatal("attachment scope")
	}
	shared(history, a, 502) // unreachable test upstream
	call("PUT", group+"/permissions", owner.Token, `{"allowed_apps":[]}`, 200)
	shared(history, a, 403)
	shared(overview, a, 403)
	call("PUT", base+"permissions/"+created.ID, owner.Token, `{"allowed_apps":["botany","inventory"]}`, 200)
	call("PUT", group, owner.Token, `{"name":"Operators","user_ids":[]}`, 200)
	if shared(overview, a, 200) != "[]" {
		t.Fatal("stale group membership")
	}
	shared(history, a, 404)
	call("DELETE", group, owner.Token, "", 200)
	source := `{"slug":"garden","label":"Garden","room":"Yard","adapter":"pimix_state","config":{"field":"ldr.analog"},"linked_module":"botany","visibility":"specific_users","user_ids":["` + created.ID + `"]}`
	var sensor struct{ ID string }
	json.Unmarshal(call("POST", base+"sensors", owner.Token, source, 200).Body.Bytes(), &sensor)
	call("PUT", base+"sensors/"+sensor.ID, owner.Token, source, 200)
	if !strings.Contains(call("GET", "/api/v1/botany/environment", a, "", 200).Body.String(), "Garden") {
		t.Fatal("missing visible source")
	}
	call("DELETE", base+"sensors/"+sensor.ID, owner.Token, "", 200)
	health := call("GET", base+"health", owner.Token, "", 200).Body.String()
	if strings.Contains(health, `"redis"`) || !strings.Contains(health, `Created group \"Operators\"`) || !strings.Contains(health, `Deleted sensor \"Garden\"`) || strings.Contains(health, created.ID) {
		t.Fatal("missing audit")
	}
	call("PATCH", "/api/v1/auth/profile", a, `{"display_name":"Operator"}`, 204)
	if !strings.Contains(call("GET", me, a, "", 200).Body.String(), `"display_name":"Operator"`) {
		t.Fatal("missing profile")
	}
	if !strings.Contains(call("GET", users, owner.Token, "", 200).Body.String(), `"active_sessions":2`) {
		t.Fatal("wrong session count")
	}
	call("POST", "/api/v1/auth/password", a, `{"current_password":"test password","new_password":"updated password"}`, 204)
	call("GET", me, b, "", 401)
	call("GET", me, a, "", 200)
	call("PATCH", path, owner.Token, `{"password":"test password"}`, 204)
	call("GET", me, a, "", 401)
	a = signIn()
	call("PATCH", path, owner.Token, `{"revoke_sessions":true}`, 204)
	call("GET", me, a, "", 401)
	a = signIn()
	call("PATCH", path, owner.Token, `{"disabled":true}`, 204)
	call("GET", me, a, "", 401)
	call("POST", login, "", operator, 401)
	call("PATCH", path, owner.Token, `{"disabled":false,"is_admin":true}`, 204)
	a = signIn()
	call("GET", users, a, "", 200)
	var ws string
	if err := pool.QueryRow(ctx, "SELECT id FROM workspaces WHERE owner_id=$1", created.ID).Scan(&ws); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"hot", "thumbs"} {
		d := filepath.Join(dir, sub, ws)
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(d, "item"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan int, 2)
	for target, token := range map[string]string{self: a, path: owner.Token} {
		go func() { results <- apiRequest(router, "PATCH", target, token, `{"is_admin":false}`).Code }()
	}
	x, y := <-results, <-results
	if (x == 204) == (y == 204) {
		t.Fatal("concurrent demotions", x, y)
	}
	if _, err := store.EnsureAdmin(ctx, "owner", "owner password"); err != nil {
		t.Fatal(err)
	}
	call("DELETE", path, owner.Token, "", 204)
	call("GET", me, a, "", 401)
	for _, sub := range []string{"hot", "thumbs"} {
		if _, err := os.Stat(filepath.Join(dir, sub, ws)); !os.IsNotExist(err) {
			t.Fatal("workspace files remain")
		}
	}
}
