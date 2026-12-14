package admin

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/jackc/pgx/v5"
	"home-keep/internal/governance"
	"home-keep/internal/httpx"
)

func (h *Handler) group(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var in struct {
		Name, Description string
		Members           []string `json:"user_ids"`
	}
	if r.Method != "DELETE" {
		if !httpx.Decode(w, r, &in) {
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if !httpx.ValidText(in.Name, 1, 64) || !httpx.ValidText(in.Description, 0, 200) || in.Members == nil {
			httpx.Error(w, 400, "invalid group or missing member list")
			return
		}
		for _, id := range in.Members {
			if !httpx.UUID(id) {
				httpx.Error(w, 400, "invalid user ID")
				return
			}
		}
	}
	h.save(w, r, "group", func(tx pgx.Tx, id, summary *string) error {
		if r.Method == "DELETE" {
			if err := tx.QueryRow(ctx, "DELETE FROM user_groups WHERE id=$1 RETURNING name", *id).Scan(&in.Name); err != nil {
				return err
			}
			*summary = fmt.Sprintf("Deleted group %q", in.Name)
			return nil
		}
		if *id == "" {
			if err := tx.QueryRow(ctx, "INSERT INTO user_groups(name,description) VALUES($1,$2) RETURNING id", in.Name, in.Description).Scan(id); err != nil {
				return err
			}
			*summary = fmt.Sprintf("Created group %q", in.Name)
		} else {
			if err := tx.QueryRow(ctx, "UPDATE user_groups SET name=$2,description=$3,updated_at=now() WHERE id=$1 RETURNING id", *id, in.Name, in.Description).Scan(id); err != nil {
				return err
			}
			*summary = fmt.Sprintf("Updated group %q (%d members)", in.Name, len(in.Members))
			if _, err := tx.Exec(ctx, "DELETE FROM user_group_members WHERE group_id=$1", *id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, "INSERT INTO user_group_members SELECT $1,u::uuid FROM unnest($2::text[]) u", *id, in.Members)
		return err
	})
}

func appNames(keys []string) string {
	if len(keys) == 0 {
		return "none"
	}
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = strings.ToUpper(k[:1]) + k[1:]
	}
	return strings.Join(names, ", ")
}

func (h *Handler) permissions(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Apps []string `json:"allowed_apps"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !validApps(in.Apps) {
		httpx.Error(w, 400, "invalid app keys")
		return
	}
	group := strings.HasPrefix(r.URL.Path, base+"groups/")
	ctx := r.Context()
	h.save(w, r, "permissions", func(tx pgx.Tx, id, summary *string) error {
		var name string
		lookup := "SELECT username FROM users WHERE id=$1 AND NOT is_admin FOR UPDATE"
		query := `INSERT INTO user_app_permissions(user_id,app_key,allowed)
 SELECT $1,k,k=ANY($3::text[]) FROM unnest($2::text[]) k
 ON CONFLICT(user_id,app_key) DO UPDATE SET allowed=excluded.allowed,updated_at=now()`
		if group {
			lookup = "SELECT name FROM user_groups WHERE id=$1 FOR UPDATE"
			query = `INSERT INTO group_app_permissions(group_id,app_key,allowed)
 SELECT $1,k,k=ANY($3::text[]) FROM unnest($2::text[]) k
 ON CONFLICT(group_id,app_key) DO UPDATE SET allowed=excluded.allowed`
		}
		if err := tx.QueryRow(ctx, lookup, *id).Scan(&name); err != nil {
			return err
		}
		subject := "user @" + name
		if group {
			subject = fmt.Sprintf("group %q", name)
		}
		*summary = fmt.Sprintf("Set direct access for %s to %s", subject, appNames(in.Apps))
		_, err := tx.Exec(ctx, query, *id, governance.Apps, in.Apps)
		return err
	})
}
