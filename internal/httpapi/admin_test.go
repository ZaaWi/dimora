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
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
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
	router := New(Options{PublicHost: "home-keep.pi", Admin: admin.New(pool, vault.RemoveWorkspace)}, auth.NewHandler(store, true), botany.NewHandler(nil, nil), inventory.NewHandler(nil), chores.NewHandler(nil), vitals.NewHandler(nil))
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
