package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"home-keep/internal/httpx"
)

type memorySessions struct {
	*Store
	users    map[string]string
	sessions map[[32]byte]Workspace
}

func (m *memorySessions) Register(ctx context.Context, username, password string) (Session, error) {
	m.users[username] = password
	return m.Login(ctx, username, password)
}

func (m *memorySessions) Login(_ context.Context, username, password string) (Session, error) {
	if m.users[username] != password {
		return Session{}, errCredentials
	}
	raw := sha256.Sum256([]byte(username))
	ws := Workspace{ID: "personal-" + username, Kind: Personal, Username: username}
	m.sessions[sha256.Sum256(raw[:])] = ws
	return Session{Token: base64.RawURLEncoding.EncodeToString(raw[:]), Workspace: ws}, nil
}

func (m *memorySessions) Resolve(_ context.Context, hash [32]byte) (Workspace, error) {
	if ws, ok := m.sessions[hash]; ok {
		return ws, nil
	}
	return Workspace{}, errCredentials
}

func (m *memorySessions) Revoke(_ context.Context, hash [32]byte) error {
	delete(m.sessions, hash)
	return nil
}

func TestWorkspaceAndSessionHandlers(t *testing.T) {
	store := &memorySessions{users: make(map[string]string), sessions: make(map[[32]byte]Workspace)}
	mux := http.NewServeMux()
	NewHandler(store, true).PublicRegistration(true).RegisterRoutes(mux)
	raw := sha256.Sum256([]byte("alice"))
	bearer := "Bearer " + base64.RawURLEncoding.EncodeToString(raw[:])

	for _, test := range []struct {
		name, method, path, mode, auth, body, contains string
		status                                         int
	}{
		{name: "anonymous home", method: "GET", path: "/api/v1/workspace", contains: homeID, status: 200},
		{name: "personal requires session", method: "GET", path: "/api/v1/workspace", mode: "personal", status: 401},
		{name: "reject arbitrary workspace", method: "GET", path: "/api/v1/workspace", mode: "personal-alice", status: 400},
		{name: "bad token never falls back", method: "GET", path: "/api/v1/workspace", mode: "home", auth: "Bearer broken", status: 401},
		{name: "invalid password", method: "POST", path: "/api/v1/auth/register", body: `{"username":"alice","password":"short"}`, status: 400},
		{name: "normalized registration", method: "POST", path: "/api/v1/auth/register", body: `{"username":" Alice ","password":"long password"}`, contains: "personal-alice", status: 201},
		{name: "wrong password", method: "POST", path: "/api/v1/auth/login", body: `{"username":"alice","password":"wrong password"}`, status: 401},
		{name: "login", method: "POST", path: "/api/v1/auth/login", body: `{"username":"alice","password":"long password"}`, contains: "personal-alice", status: 200},
		{name: "token selects personal", method: "GET", path: "/api/v1/workspace", auth: bearer, contains: "personal-alice", status: 200},
		{name: "explicit home", method: "GET", path: "/api/v1/workspace", mode: "home", auth: bearer, contains: homeID, status: 200},
		{name: "logout", method: "DELETE", path: "/api/v1/auth/session", auth: bearer, status: 204},
		{name: "revoked token rejected", method: "GET", path: "/api/v1/workspace", auth: bearer, status: 401},
	} {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			req.Header.Set("Content-Type", "application/json")
			if test.mode != "" {
				req.Header.Set("X-Workspace", test.mode)
			}
			if test.auth != "" {
				req.Header.Set("Authorization", test.auth)
			}
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, req)
			if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.contains) {
				t.Fatalf("got %d %s, want %d containing %q", rec.Code, rec.Body.String(), test.status, test.contains)
			}
		})
	}
}

func TestDisabledPersonalMode(t *testing.T) {
	handler := NewHandler(&memorySessions{}, false)
	mux := http.NewServeMux()
	handler.RegisterRoutes(mux)
	mux.Handle("GET /module", handler.Workspace(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, FromContext(r.Context()))
	})))
	for path, status := range map[string]int{"/module": 200, "/api/v1/workspace": 200, "/api/v1/auth/login": 403} {
		method := http.MethodGet
		if path == "/api/v1/auth/login" {
			method = http.MethodPost
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
		if rec.Code != status {
			t.Errorf("%s returned %d, want %d", path, rec.Code, status)
		}
	}
}

func TestIdentityEndpointStartsInHomeMode(t *testing.T) {
	store := &memorySessions{users: map[string]string{"alice": "long password"}, sessions: make(map[[32]byte]Workspace)}
	mux := http.NewServeMux()
	NewHandler(store, true).PublicRegistration(true).RegisterRoutes(mux)
	session, _ := store.Login(context.Background(), "alice", "long password")

	for _, test := range []struct {
		name, auth, workspace, contains string
		status                          int
	}{
		{"anonymous visitors land in Home without logging in", "", "", `"authenticated":false,"mode":"home"`, 200},
		{"valid token is Personal", "Bearer " + session.Token, "", `"authenticated":true,"mode":"personal"`, 200},
		{"signed-in user can view Home", "Bearer " + session.Token, "home", `"authenticated":true,"mode":"home"`, 200},
		{"stale token is rejected", "Bearer " + strings.Repeat("A", 43), "", "", 401},
	} {
		req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
		if test.auth != "" {
			req.Header.Set("Authorization", test.auth)
		}
		if test.workspace != "" {
			req.Header.Set("X-Workspace", test.workspace)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != test.status || !strings.Contains(rec.Body.String(), test.contains) {
			t.Errorf("%s: got %d %s", test.name, rec.Code, rec.Body)
		}
	}
}

func TestPrivateRegistrationAndCookieScope(t *testing.T) {
	store := &memorySessions{users: map[string]string{"alice": "test password"}, sessions: make(map[[32]byte]Workspace)}
	mux := http.NewServeMux()
	h := NewHandler(store, true)
	h.RegisterRoutes(mux)
	mux.Handle("/api/v1/admin/", h.RequireAdmin(http.NotFoundHandler()))
	call := func(method, path, mode string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(`{"username":"alice","password":"test password"}`))
		r.Header.Set("Content-Type", "application/json")
		if mode != "" {
			r.Header.Set("X-Workspace", mode)
		}
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w
	}
	call("POST", "/api/v1/auth/register", "", nil, 403)
	login := call("POST", "/api/v1/auth/login", "", nil, 200)
	c := login.Result().Cookies()[0]
	if !c.HttpOnly || strings.Contains(login.Body.String(), c.Value) {
		t.Fatal("exposed credential")
	}
	if !strings.Contains(call("GET", "/api/v1/workspace", Home, c, 200).Body.String(), homeID) {
		t.Fatal("cookie changed Home scope")
	}
	if !strings.Contains(call("GET", "/api/v1/auth/me", Personal, c, 200).Body.String(), `"is_admin":false`) {
		t.Fatal("missing role")
	}
	call("GET", "/api/v1/admin/users", Personal, nil, 401)
	call("GET", "/api/v1/admin/users", Personal, c, 403)
}
