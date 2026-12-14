package httpapi

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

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

func TestFamilyAccounts(t *testing.T) {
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
	router := New(Options{Sensors: hub, Policy: &governance.Cache{DB: pool}, PublicHost: "home-keep.pi", Admin: control}, auth.NewHandler(store, true), botany.NewHandler(nil, nil), inventory.NewHandler(nil), chores.NewHandler(nil), vitals.NewHandler(nil))
	const users = "/api/v1/admin/users"
	const login = "/api/v1/auth/login"
	const me = "/api/v1/auth/me"
	const dad = `{"username":"dad","password":"family password"}`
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
	call("POST", "/api/v1/auth/register", "", dad, 403)
	call("GET", users, "", "", 401)
	call("POST", users, owner.Token, `{"username":"BAD","password":"family password"}`, 400)
	self := users + "/" + strings.ToUpper(owner.Workspace.UserID)
	call("PATCH", self, owner.Token, `{"disabled":true}`, 409)
	call("PATCH", self, owner.Token, `{"is_admin":false}`, 409)
	call("DELETE", self, owner.Token, "", 409)
	var created struct{ ID string }
	if err := json.Unmarshal(call("POST", users, owner.Token, dad, 201).Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	path := users + "/" + created.ID
	signIn := func() string {
		c := call("POST", login, "", dad, 200).Result().Cookies()[0]
		if !c.HttpOnly || c.Value == "" {
			t.Fatal("missing session cookie")
		}
		return c.Value
	}
	a, b := signIn(), signIn()
	call("GET", users, a, "", 403)
	const base = "/api/v1/admin/"
	const sources = "/api/v1/sensors/sources"
	call("GET", sources, "", "", 403)
	call("GET", sources, a, "", 403)
	call("GET", base+"settings", owner.Token, "", 200)
	call("PUT", base+"permissions/"+created.ID, owner.Token, `{"allowed_apps":["sensors","botany"]}`, 200)
	call("GET", "/api/v1/chores/tasks", a, "", 403)
	if strings.TrimSpace(call("GET", sources, a, "", 200).Body.String()) != "[]" {
		t.Fatal("private sources exposed")
	}
	call("POST", base+"rules", owner.Token, `{"label":"test","kind":"cidr","cidr":"192.0.2.0/24"}`, 200)
	if !strings.Contains(call("GET", me, "", "", 200).Body.String(), "family_lan") {
		t.Fatal("rule not loaded")
	}
	call("POST", base+"rules", owner.Token, `{"label":"blocked","tier":"deny","kind":"range","range_start":"192.0.2.1","range_end":"192.0.2.10"}`, 200)
	call("POST", login, "", dad, 403)
	call("PUT", base+"policy", owner.Token, `{"unknown_guest_mode":"login_only","family_lan_default_apps":[],"new_member_default_apps":[]}`, 200)
	var settings struct{ Rules []struct{ ID string } }
	json.Unmarshal(call("GET", base+"settings", owner.Token, "", 200).Body.Bytes(), &settings)
	for _, rule := range settings.Rules {
		call("DELETE", base+"rules/"+rule.ID, owner.Token, "", 200)
	}
	source := `{"slug":"garden","label":"Garden","room":"Yard","adapter":"pimix_state","config":{"field":"ldr.analog"},"linked_module":"botany","visibility":"specific_users","user_ids":["` + created.ID + `"]}`
	var sensor struct{ ID string }
	json.Unmarshal(call("POST", base+"sensors", owner.Token, source, 200).Body.Bytes(), &sensor)
	call("PUT", base+"sensors/"+sensor.ID, owner.Token, source, 200)
	if !strings.Contains(call("GET", "/api/v1/botany/environment", a, "", 200).Body.String(), "Garden") {
		t.Fatal("missing visible source")
	}
	call("DELETE", base+"sensors/"+sensor.ID, owner.Token, "", 200)
	if !strings.Contains(call("GET", base+"health", owner.Token, "", 200).Body.String(), "sensor.delete") {
		t.Fatal("missing audit")
	}
	call("PATCH", "/api/v1/auth/profile", a, `{"display_name":"Dad"}`, 204)
	if !strings.Contains(call("GET", me, a, "", 200).Body.String(), `"display_name":"Dad"`) {
		t.Fatal("missing profile")
	}
	if !strings.Contains(call("GET", users, owner.Token, "", 200).Body.String(), `"active_sessions":2`) {
		t.Fatal("wrong session count")
	}
	call("POST", "/api/v1/auth/password", a, `{"current_password":"family password","new_password":"updated password"}`, 204)
	call("GET", me, b, "", 401)
	call("GET", me, a, "", 200)
	call("PATCH", path, owner.Token, `{"password":"family password"}`, 204)
	call("GET", me, a, "", 401)
	a = signIn()
	call("PATCH", path, owner.Token, `{"disabled":true}`, 204)
	call("GET", me, a, "", 401)
	call("POST", login, "", dad, 401)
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
