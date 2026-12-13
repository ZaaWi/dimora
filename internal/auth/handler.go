package auth

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"home-keep/internal/httpx"
)

type sessionStore interface {
	Profile(context.Context, string, string) error
	ChangePassword(context.Context, string, [32]byte, string, string) error
	Register(context.Context, string, string) (Session, error)
	Login(context.Context, string, string) (Session, error)
	Resolve(context.Context, [32]byte) (Workspace, error)
	Revoke(context.Context, [32]byte) error
}

type Handler struct {
	registration bool
	store        sessionStore
	enabled      bool
	hashing      chan struct{}
}

func NewHandler(store sessionStore, enabled bool) *Handler {
	return &Handler{store: store, enabled: enabled, hashing: make(chan struct{}, 4)}
}

func (h *Handler) PublicRegistration(enabled bool) *Handler { h.registration = enabled; return h }

func (h *Handler) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("PATCH /api/v1/auth/profile", h.profile)
	mux.HandleFunc("POST /api/v1/auth/password", h.password)
	mux.HandleFunc("POST /api/v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		if !h.registration {
			httpx.Error(w, 403, "public registration is disabled")
			return
		}
		h.credentials(h.store.Register, http.StatusCreated)(w, r)
	})
	mux.HandleFunc("POST /api/v1/auth/login", h.credentials(h.store.Login, http.StatusOK))
	mux.HandleFunc("DELETE /api/v1/auth/session", h.logout)
	mux.Handle("GET /api/v1/workspace", h.Workspace(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.JSON(w, http.StatusOK, FromContext(r.Context()))
	})))
	mux.HandleFunc("GET /api/v1/auth/me", h.me)
}

type identity struct {
	Authenticated   bool       `json:"authenticated"`
	Mode            string     `json:"mode"`
	PersonalEnabled bool       `json:"personal_enabled"`
	Workspace       Workspace  `json:"workspace"`
	User            *Principal `json:"user"`
}

type Principal struct {
	DisplayName string `json:"display_name"`
	IsAdmin     bool   `json:"is_admin"`
	ID          string `json:"id"`
	Username    string `json:"username"`
}

// me tells the SPA which mode it is in. Anonymous callers are in Home mode with
// no login wall; a bad or expired token is a 401 so clients can drop it.
func (h *Handler) me(w http.ResponseWriter, r *http.Request) {
	out := identity{Mode: Home, PersonalEnabled: h.enabled, Workspace: Workspace{ID: homeID, Kind: Home}}
	_, cookieErr := r.Cookie("dimora")
	if len(r.Header.Values("Authorization")) != 0 || (cookieErr == nil && r.Header.Get("X-Workspace") == Personal) {
		ws, _, ok := h.authenticate(w, r)
		if !ok {
			return
		}
		out.Authenticated, out.User = true, &Principal{ID: ws.UserID, Username: ws.Username, DisplayName: ws.DisplayName, IsAdmin: ws.IsAdmin}
		if r.Header.Get("X-Workspace") != Home {
			out.Mode, out.Workspace = Personal, ws
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)

func (h *Handler) credentials(action func(context.Context, string, string) (Session, error), status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.enabled {
			httpx.Error(w, http.StatusForbidden, "Personal mode is disabled")
			return
		}
		var input struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if !httpx.Decode(w, r, &input) {
			return
		}
		input.Username = strings.ToLower(strings.TrimSpace(input.Username))
		if !ValidUsername(input.Username) || !ValidPassword(input.Password) {
			httpx.Error(w, http.StatusBadRequest, "username must be 3–32 letters, digits or underscores and password 12–72 bytes")
			return
		}
		select {
		case h.hashing <- struct{}{}:
			defer func() { <-h.hashing }()
		default:
			w.Header().Set("Retry-After", "1")
			httpx.Error(w, http.StatusTooManyRequests, "authentication is busy")
			return
		}

		session, err := action(r.Context(), input.Username, input.Password)
		if errors.Is(err, errCredentials) {
			unauthorized(w)
			return
		}
		if err != nil {
			httpx.StoreError(w, r, err)
			return
		}
		setCookie(w, r, session)
		httpx.JSON(w, status, session)
	}
}

func (h *Handler) logout(w http.ResponseWriter, r *http.Request) {
	_, hash, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	if err := h.store.Revoke(r.Context(), hash); err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	setCookie(w, r, Session{})
	w.WriteHeader(http.StatusNoContent)
}
