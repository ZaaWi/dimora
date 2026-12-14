package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"

	"home-keep/internal/httpx"
)

const (
	Home     = "home"
	Personal = "personal"
	homeID   = "00000000-0000-0000-0000-000000000001"

	// HomeWorkspaceID identifies the shared Home workspace for unauthenticated pollers.
	HomeWorkspaceID = homeID
)

type Workspace struct {
	SessionID   string `json:"-"`
	DisplayName string `json:"-"`
	IsAdmin     bool   `json:"-"`
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	UserID      string `json:"user_id,omitempty"`
	Username    string `json:"username,omitempty"`
}

type workspaceKey struct{}

func FromContext(ctx context.Context) Workspace {
	ws, _ := ctx.Value(workspaceKey{}).(Workspace)
	return ws
}

func (h *Handler) PersonalEnabled() bool { return h.enabled }

func (h *Handler) Workspace(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mode := r.Header.Get("X-Workspace")
		if len(r.Header.Values("X-Workspace")) > 1 || (mode != "" && mode != Home && mode != Personal) {
			httpx.Error(w, http.StatusBadRequest, "X-Workspace must be home or personal")
			return
		}

		ws := Workspace{ID: homeID, Kind: Home}
		_, cookieErr := r.Cookie("dimora")
		if len(r.Header.Values("Authorization")) != 0 || cookieErr == nil || (mode == Personal && r.URL.Path != "/api/v1/auth/me") {
			var ok bool
			ws, _, ok = h.authenticate(w, r)
			if !ok {
				return
			}
		}
		c := caller(r.Context(), ws)
		if c.Blocked {
			httpx.Error(w, 403, "network access denied")
			return
		}
		ctx := context.WithValue(r.Context(), callerKey{}, c)
		if mode == Home {
			ws = Workspace{ID: homeID, Kind: Home}
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, workspaceKey{}, ws)))
	})
}

func (h *Handler) authenticate(w http.ResponseWriter, r *http.Request) (Workspace, [32]byte, bool) {
	var hash [32]byte
	if !h.enabled {
		httpx.Error(w, http.StatusForbidden, "Personal mode is disabled")
		return Workspace{}, hash, false
	}
	if len(r.Header.Values("Authorization")) == 0 {
		if c, err := r.Cookie("dimora"); err == nil {
			r.Header.Set("Authorization", "Bearer "+c.Value)
		}
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(r.Header.Values("Authorization")) != 1 || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		unauthorized(w)
		return Workspace{}, hash, false
	}
	token, err := base64.RawURLEncoding.Strict().DecodeString(parts[1])
	if err != nil || len(token) != 32 || len(parts[1]) != 43 {
		unauthorized(w)
		return Workspace{}, hash, false
	}
	hash = sha256.Sum256(token)
	ws, err := h.store.Resolve(r.Context(), hash)
	if errors.Is(err, errCredentials) {
		setCookie(w, r, Session{})
		unauthorized(w)
		return Workspace{}, hash, false
	}
	if err != nil {
		httpx.StoreError(w, r, err)
		return Workspace{}, hash, false
	}
	if expected := r.Header.Get("X-User-ID"); expected != "" && expected != ws.UserID {
		unauthorized(w)
		return Workspace{}, hash, false
	}
	return ws, hash, true
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", "Bearer")
	httpx.Error(w, http.StatusUnauthorized, "invalid or missing credentials")
}
