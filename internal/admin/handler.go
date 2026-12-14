package admin

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"home-keep/internal/auth"
	"home-keep/internal/cache"
	"home-keep/internal/httpx"
	"home-keep/internal/sensors"
)

type Handler struct {
	Hub     *sensors.Hub
	Redis   *cache.Redis
	Disk    func() (int64, int64, error)
	Build   string
	db      *pgxpool.Pool
	cleanup func(string) error
}

func New(db *pgxpool.Pool, cleanup func(string) error) *Handler {
	return &Handler{db: db, cleanup: cleanup}
}

func (h *Handler) Routes() http.Handler {
	m := http.NewServeMux()
	const users = "/api/v1/admin/users"
	m.HandleFunc("GET "+users, h.list)
	m.HandleFunc("POST "+users, h.create)
	m.HandleFunc("PATCH "+users+"/{id}", h.change)
	m.HandleFunc("DELETE "+users+"/{id}", h.change)
	m.HandleFunc("DELETE "+users+"/{id}/sessions/{sessionId}", h.revokeSession)
	h.controls(m)
	return m
}

type activeSession struct {
	ID        string     `json:"session_id"`
	ClientIP  string     `json:"client_ip"`
	UserAgent string     `json:"user_agent"`
	Created   *time.Time `json:"created_at"`
	LastSeen  time.Time  `json:"last_seen_at"`
	Expires   time.Time  `json:"expires_at"`
	Current   bool       `json:"is_current"`
}

type user struct {
	auth.Principal
	Apps         []string        `json:"allowed_apps"`
	Disabled     bool            `json:"disabled"`
	Created      time.Time       `json:"created_at"`
	Login        *time.Time      `json:"last_login_at"`
	Sessions     []activeSession `json:"sessions"`
	SessionCount int             `json:"active_sessions"`
	Count        int64           `json:"item_count"`
	Total        int64           `json:"total_bytes"`
	Local        int64           `json:"local_bytes"`
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `SELECT ARRAY(SELECT app_key FROM user_app_permissions WHERE user_id=u.id AND allowed),u.id,u.username,u.display_name,u.is_admin,u.disabled,u.created_at,u.last_login_at,
 (SELECT coalesce(json_agg(json_build_object(
 'session_id',s.id,'client_ip',s.client_ip,'user_agent',s.user_agent,'created_at',s.created_at,
 'last_seen_at',s.last_seen_at,'expires_at',s.expires_at,'is_current',s.id=$1::uuid)
 ORDER BY s.last_seen_at DESC,s.id),'[]') FROM sessions s WHERE s.user_id=u.id AND s.expires_at>now()),
 count(i.id),coalesce(sum(i.size_bytes),0)::bigint,
 coalesce(sum(i.size_bytes) FILTER (WHERE i.local_rel_path<>''),0)::bigint
 FROM users u LEFT JOIN workspaces w ON w.owner_id=u.id
 LEFT JOIN cassetto_items i ON i.workspace_id=w.id GROUP BY u.id ORDER BY u.username`, auth.FromContext(r.Context()).SessionID)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	defer rows.Close()
	out := []user{}
	for rows.Next() {
		var u user
		if err := rows.Scan(&u.Apps, &u.ID, &u.Username, &u.DisplayName, &u.IsAdmin, &u.Disabled, &u.Created, &u.Login, &u.Sessions, &u.Count, &u.Total, &u.Local); err != nil {
			httpx.StoreError(w, r, err)
			return
		}
		u.SessionCount = len(u.Sessions)
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, out)
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Username    string `json:"username"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
		Admin       bool   `json:"is_admin"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !auth.ValidUsername(in.Username) || !auth.ValidPassword(in.Password) || !httpx.ValidText(in.DisplayName, 0, 80) {
		httpx.Error(w, 400, "use 3–32 lowercase letters, digits or underscores, a display name up to 80 characters and a 12–72 byte password")
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		httpx.Error(w, 500, "cannot secure password")
		return
	}
	ctx := r.Context()
	var id string
	summary := "Created user @" + in.Username
	err = h.mutate(r, "user.create", &summary, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `INSERT INTO users (username,display_name,password_hash,is_admin)
 SELECT $1,$2,$3,$4 FROM users WHERE id=$5 AND is_admin AND NOT disabled FOR SHARE RETURNING id`, in.Username, in.DisplayName, hash, in.Admin, auth.FromContext(ctx).UserID).Scan(&id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO workspaces(kind,owner_id) VALUES ('personal',$1)", id)
		return err
	})
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 201, map[string]string{"id": id})
}

var protected = errors.New("cannot remove your own access or the last active administrator")

func (h *Handler) change(w http.ResponseWriter, r *http.Request) {
	id, ok := httpx.PathID(w, r, "id")
	if !ok {
		return
	}
	id = strings.ToLower(id)
	ctx := r.Context()
	actor := auth.FromContext(ctx).UserID
	deleting := r.Method == "DELETE"
	var patch struct {
		Revoke   bool    `json:"revoke_sessions"`
		Name     *string `json:"display_name"`
		Admin    *bool   `json:"is_admin"`
		Disabled *bool   `json:"disabled"`
		Password *string `json:"password"`
	}
	if !deleting && !httpx.Decode(w, r, &patch) {
		return
	}
	if patch.Name != nil && !httpx.ValidText(*patch.Name, 0, 80) {
		httpx.Error(w, 400, "display name must be at most 80 characters")
		return
	}
	disable := patch.Disabled != nil && *patch.Disabled
	removing := deleting || disable || patch.Admin != nil && !*patch.Admin
	if actor == id && removing {
		httpx.Error(w, 409, protected.Error())
		return
	}
	var hash []byte
	if patch.Password != nil {
		if actor == id {
			httpx.Error(w, 409, "change your own password in My account")
			return
		}
		if !auth.ValidPassword(*patch.Password) {
			httpx.Error(w, 400, "password must be 12–72 bytes")
			return
		}
		var err error
		hash, err = auth.HashPassword(*patch.Password)
		if err != nil {
			httpx.Error(w, 500, "cannot secure password")
			return
		}
	}
	var workspace string
	action := "user.update"
	if deleting {
		action = "user.delete"
	} else if hash != nil {
		action = "user.reset_password"
	}
	var summary string
	err := h.mutate(r, action, &summary, func(tx pgx.Tx) error {
		// Lock administrators in a consistent order and recheck the actor after waiting.
		rows, err := tx.Query(ctx, "SELECT id::text FROM users WHERE is_admin AND NOT disabled ORDER BY id FOR UPDATE")
		if err != nil {
			return err
		}
		admins, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		active := false
		for _, admin := range admins {
			if admin == actor {
				active = true
			}
			if removing && admin == id && len(admins) == 1 {
				return protected
			}
		}
		if !active {
			return protected
		}
		var username string
		if err := tx.QueryRow(ctx, "SELECT username FROM users WHERE id=$1 FOR UPDATE", id).Scan(&username); err != nil {
			return err
		}
		changes := []string{}
		if patch.Name != nil {
			changes = append(changes, "display name updated")
		}
		if patch.Admin != nil {
			if *patch.Admin {
				changes = append(changes, "admin granted")
			} else {
				changes = append(changes, "admin removed")
			}
		}
		if patch.Disabled != nil {
			if disable {
				changes = append(changes, "disabled")
			} else {
				changes = append(changes, "enabled")
			}
		}
		if hash != nil {
			changes = append(changes, "password reset")
		}
		if patch.Revoke {
			changes = append(changes, "sessions revoked")
		}
		summary = "Updated user @" + username
		if len(changes) > 0 {
			summary += " (" + strings.Join(changes, ", ") + ")"
		}
		if deleting {
			summary = "Deleted user @" + username
			if err := tx.QueryRow(ctx, "SELECT id FROM workspaces WHERE owner_id=$1", id).Scan(&workspace); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, "DELETE FROM users WHERE id=$1", id)
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE users SET display_name=coalesce($2,display_name),is_admin=coalesce($3,is_admin),
 disabled=coalesce($4,disabled),password_hash=coalesce($5,password_hash) WHERE id=$1`, id, patch.Name, patch.Admin, patch.Disabled, hash)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		if patch.Revoke || disable || hash != nil {
			_, err = tx.Exec(ctx, "DELETE FROM sessions WHERE user_id=$1", id)
		}
		return err
	})
	if errors.Is(err, protected) {
		httpx.Error(w, 409, protected.Error())
		return
	}
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	if deleting && h.cleanup(workspace) != nil {
		httpx.Error(w, 500, "account deleted but local file cleanup failed")
		return
	}
	w.WriteHeader(204)
}

func (h *Handler) revokeSession(w http.ResponseWriter, r *http.Request) {
	userID, ok := httpx.PathID(w, r, "id")
	if !ok {
		return
	}
	sessionID, ok := httpx.PathID(w, r, "sessionId")
	if !ok {
		return
	}
	var summary string
	err := h.mutate(r, "user.revoke_session", &summary, func(tx pgx.Tx) error {
		var ip, username string
		err := tx.QueryRow(r.Context(), `DELETE FROM sessions s USING users u
 WHERE s.user_id=u.id AND u.id=$1 AND s.id=$2 AND s.expires_at>now()
 RETURNING s.client_ip,u.username`, userID, sessionID).Scan(&ip, &username)
		if err != nil {
			return err
		}
		summary = "Revoked session"
		if ip != "" {
			summary += " from " + ip
		}
		summary += " for @" + username
		return nil
	})
	httpx.Deleted(w, r, err)
}
