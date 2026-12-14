package auth

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/bcrypt"
	"home-keep/internal/httpx"
)

func setCookie(w http.ResponseWriter, r *http.Request, s Session) {
	c := &http.Cookie{Name: "dimora", Path: "/api/v1/", Value: s.Token, Expires: s.ExpiresAt, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"}
	if s.Token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func (h *Handler) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, _, ok := h.authenticate(w, r)
		if !ok {
			return
		}
		if !ws.IsAdmin {
			httpx.Error(w, 403, "administrator access required")
			return
		}
		next.ServeHTTP(w, r.WithContext(context.WithValue(context.WithValue(r.Context(), callerKey{}, caller(r.Context(), ws)), workspaceKey{}, ws)))
	})
}

func ValidUsername(name string) bool { return usernamePattern.MatchString(name) }
func ValidPassword(p string) bool    { return len(p) >= 12 && len(p) <= 72 }
func HashPassword(p string) ([]byte, error) {
	return bcrypt.GenerateFromPassword([]byte(p), passwordCost)
}

func (h *Handler) profile(w http.ResponseWriter, r *http.Request) {
	ws, _, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var in struct {
		Name *string `json:"display_name"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if in.Name == nil || !httpx.ValidText(*in.Name, 0, 80) {
		httpx.Error(w, 400, "display name must be at most 80 characters")
		return
	}
	if err := h.store.Profile(r.Context(), ws.UserID, *in.Name); err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Store) Profile(ctx context.Context, id, name string) error {
	_, err := s.pool.Exec(ctx, "UPDATE users SET display_name=$2 WHERE id=$1 AND NOT disabled", id, name)
	return err
}

func (h *Handler) password(w http.ResponseWriter, r *http.Request) {
	ws, digest, ok := h.authenticate(w, r)
	if !ok {
		return
	}
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !ValidPassword(in.New) || !ValidPassword(in.Current) {
		httpx.Error(w, 400, "passwords must be 12–72 bytes")
		return
	}
	select {
	case h.hashing <- struct{}{}:
		defer func() { <-h.hashing }()
	default:
		httpx.Error(w, 429, "authentication is busy")
		return
	}
	err := h.store.ChangePassword(r.Context(), ws.UserID, digest, in.Current, in.New)
	if errors.Is(err, errCredentials) {
		httpx.Error(w, 403, "current password is incorrect")
		return
	}
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	w.WriteHeader(204)
}

func (s *Store) ChangePassword(ctx context.Context, id string, digest [32]byte, current, next string) error {
	var old []byte
	if err := s.pool.QueryRow(ctx, "SELECT password_hash FROM users WHERE id=$1 AND NOT disabled", id).Scan(&old); err != nil {
		return err
	}
	if bcrypt.CompareHashAndPassword(old, []byte(current)) != nil {
		return errCredentials
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE users SET password_hash=$2 WHERE id=$1 AND NOT disabled AND password_hash=$3", id, hash, old)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return errCredentials
		}
		_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1 AND token_hash NOT IN ($2,$3)", id, s.sessionHash(digest), digest[:])
		return err
	})
}
