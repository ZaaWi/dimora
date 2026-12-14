package admin

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"home-keep/internal/auth"
	"home-keep/internal/governance"
	"home-keep/internal/httpx"
	"home-keep/internal/sensors"
)

const base = "/api/v1/admin/"

func (h *Handler) controls(m *http.ServeMux) {
	m.HandleFunc("GET "+base+"settings", h.settings)
	m.HandleFunc("GET "+base+"health", h.health)
	m.HandleFunc("PUT "+base+"policy", h.policy)
	m.HandleFunc("PUT "+base+"permissions/{id}", h.permissions)
	for name, fn := range map[string]http.HandlerFunc{"rules": h.rule, "sensors": h.source} {
		m.HandleFunc("POST "+base+name, fn)
		m.HandleFunc("PUT "+base+name+"/{id}", fn)
		m.HandleFunc("DELETE "+base+name+"/{id}", fn)
	}
	m.HandleFunc("POST "+base+"sensors/test", h.source)
}

// Audit only server-defined actions and resource IDs. Never store request bodies.
func (h *Handler) mutate(r *http.Request, action string, target *string, fn func(pgx.Tx) error) error {
	ctx := r.Context()
	actor := auth.FromContext(ctx)
	return pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO admin_audit_log(actor_user_id,actor_username,action,target)
 SELECT id,username,$2,$3 FROM users WHERE id=$1 AND is_admin AND NOT disabled FOR SHARE`, actor.UserID, action, *target)
		if err == nil && tag.RowsAffected() != 1 {
			return protected
		}
		return err
	})
}
func (h *Handler) save(w http.ResponseWriter, r *http.Request, name string, fn func(pgx.Tx, *string) error) {
	id := r.PathValue("id")
	if id != "" && !httpx.UUID(id) {
		httpx.Error(w, 400, "invalid ID")
		return
	}
	if name == "policy" {
		id = "1"
	}
	err := h.mutate(r, name+"."+strings.ToLower(r.Method), &id, func(tx pgx.Tx) error { return fn(tx, &id) })
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]string{"id": id})
}
func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var policy map[string]any
	var rules []map[string]any
	err := h.db.QueryRow(ctx, `SELECT to_jsonb(p)-'id'-'updated_at',
 (SELECT coalesce(jsonb_agg(to_jsonb(n)-'created_at'-'updated_at' ORDER BY priority,(tier='deny') DESC,id),'[]') FROM network_rules n) FROM portal_network_policy p WHERE id=1`).Scan(&policy, &rules)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	sources, err := h.Hub.Sources(ctx)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"connection": auth.Current(ctx).Decision, "policy": policy, "rules": rules, "sensors": sources})
}
func validApps(apps []string) bool {
	for _, a := range apps {
		if !slices.Contains(governance.Apps, a) {
			return false
		}
	}
	return apps != nil
}
func (h *Handler) policy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Guest  string   `json:"unknown_guest_mode"`
		Family []string `json:"family_lan_default_apps"`
		Member []string `json:"new_member_default_apps"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !validApps(in.Family) || !validApps(in.Member) || slices.Contains(in.Family, "vitals") || slices.Contains(in.Family, "cassetto") {
		httpx.Error(w, 400, "invalid app presets")
		return
	}
	h.save(w, r, "policy", func(tx pgx.Tx, id *string) error {
		_, err := tx.Exec(r.Context(), `UPDATE portal_network_policy SET unknown_guest_mode=$1,family_lan_default_apps=$2,new_member_default_apps=$3,updated_at=now() WHERE id=1`, in.Guest, in.Family, in.Member)
		return err
	})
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
	h.save(w, r, "permissions", func(tx pgx.Tx, id *string) error {
		tag, err := tx.Exec(r.Context(), `INSERT INTO user_app_permissions(user_id,app_key,allowed)
 SELECT id,k,k=ANY($3::text[]) FROM users CROSS JOIN unnest($2::text[]) k WHERE id=$1 AND NOT is_admin
 ON CONFLICT(user_id,app_key) DO UPDATE SET allowed=excluded.allowed,updated_at=now()`, *id, governance.Apps, in.Apps)
		if err == nil && tag.RowsAffected() == 0 {
			return pgx.ErrNoRows
		}
		return err
	})
}

type rule struct {
	ID, Label, Kind, CIDR, Tier, Notes string
	Start                              string `json:"range_start"`
	End                                string `json:"range_end"`
	Priority                           int
	Enabled                            bool
}

func (h *Handler) rule(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	in := rule{Priority: 100, Enabled: true, Tier: "family_lan"}
	if r.Method != "DELETE" {
		if !httpx.Decode(w, r, &in) {
			return
		}
		p, e := netip.ParsePrefix(in.CIDR)
		a, _ := netip.ParseAddr(in.Start)
		b, _ := netip.ParseAddr(in.End)
		if in.Kind == "cidr" && e == nil && p.Addr().Is4() {
			in.CIDR = p.Masked().String()
			in.Start = ""
			in.End = ""
		} else if in.Kind == "range" && a.Is4() && b.Is4() && a.Compare(b) <= 0 {
			in.CIDR = ""
		} else {
			httpx.Error(w, 400, "enter an IPv4 CIDR or ordered IPv4 range")
			return
		}
	}
	h.save(w, r, "rule", func(tx pgx.Tx, id *string) error {
		if r.Method == "DELETE" {
			return tx.QueryRow(ctx, "DELETE FROM network_rules WHERE id=$1 RETURNING id", *id).Scan(id)
		}
		args := []any{in.Label, in.Kind, in.CIDR, in.Start, in.End, in.Tier, in.Enabled, in.Priority, in.Notes}
		query := `INSERT INTO network_rules(label,kind,cidr,range_start,range_end,tier,enabled,priority,notes) VALUES ($1,$2,nullif($3,'')::cidr,nullif($4,'')::inet,nullif($5,'')::inet,$6,$7,$8,$9) RETURNING id`
		if *id != "" {
			args = append(args, *id)
			query = `UPDATE network_rules SET label=$1,kind=$2,cidr=nullif($3,'')::cidr,range_start=nullif($4,'')::inet,range_end=nullif($5,'')::inet,tier=$6,enabled=$7,priority=$8,notes=$9,updated_at=now() WHERE id=$10 RETURNING id`
		}
		return tx.QueryRow(ctx, query, args...).Scan(id)
	})
}
func (h *Handler) source(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	s := sensors.Source{Display: sensors.Display{Kind: "custom", Decimals: 1}, Enabled: true, Order: 100, Stale: 60, Visibility: "admin_only"}
	if r.Method != "DELETE" {
		if !httpx.Decode(w, r, &s) {
			return
		}
		if !s.Valid() {
			httpx.Error(w, 400, "invalid sensor adapter, field, metric or destination")
			return
		}
		if r.URL.Path == base+"sensors/test" {
			httpx.JSON(w, 200, h.Hub.Read(ctx, s))
			return
		}
		if strings.TrimSpace(s.Label) == "" || strings.TrimSpace(s.Room) == "" || s.Location != "" && !httpx.UUID(s.Location) {
			httpx.Error(w, 400, "check label, room and location")
			return
		}
		for _, u := range s.Users {
			if !httpx.UUID(u) {
				httpx.Error(w, 400, "invalid member")
				return
			}
		}
	}
	h.save(w, r, "sensor", func(tx pgx.Tx, id *string) error {
		if r.Method == "DELETE" {
			return tx.QueryRow(ctx, "DELETE FROM sensor_sources WHERE id=$1 RETURNING id", *id).Scan(id)
		}
		args := []any{s.Slug, s.Label, s.Room, s.Kind, s.Adapter, s.Config, s.Unit, s.Decimals, s.Stale, s.Visibility, s.Linked, s.Location, s.Order, s.Enabled}
		query := `INSERT INTO sensor_sources(slug,label,room,kind,adapter,config,unit,decimals,stale_after_sec,visibility,linked_module,linked_location_id,sort_order,enabled)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,nullif($11,''),nullif($12,'')::uuid,$13,$14) RETURNING id`
		if *id != "" {
			args = append(args, *id)
			query = `UPDATE sensor_sources SET slug=$1,label=$2,room=$3,kind=$4,adapter=$5,config=$6,unit=$7,decimals=$8,stale_after_sec=$9,visibility=$10,linked_module=nullif($11,''),linked_location_id=nullif($12,'')::uuid,sort_order=$13,enabled=$14,updated_at=now() WHERE id=$15 RETURNING id`
		}
		if err := tx.QueryRow(ctx, query, args...).Scan(id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "DELETE FROM sensor_source_users WHERE source_id=$1", *id); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO sensor_source_users SELECT $1,u::uuid FROM unnest($2::text[]) u", *id, s.Users)
		return err
	})
}
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	data := map[string]any{"build": h.Build, "connection": auth.Current(ctx).Decision, "postgres": h.db.Ping(ctx) == nil, "redis": h.Redis.Healthy(ctx), "pimix": h.Hub.Climate.Healthy(ctx)}
	if h.Disk != nil {
		total, free, err := h.Disk()
		if err == nil {
			data["total"] = total
			data["free"] = free
		}
	}
	var audit []map[string]any
	var queued int64
	var enabled, connected bool
	err := h.db.QueryRow(ctx, `SELECT (SELECT coalesce(jsonb_agg(a),'[]') FROM (SELECT actor_username,action,target,detail,created_at FROM admin_audit_log ORDER BY created_at DESC LIMIT 50) a),
 (SELECT count(*) FROM cassetto_items WHERE sync_state NOT IN ('synced','cloud_only')),sync_enabled,cloud_connected FROM cassetto_ops_config`).Scan(&audit, &queued, &enabled, &connected)
	if err == nil {
		data["audit"] = audit
		data["queued"] = queued
		data["sync"] = enabled
		data["connected"] = connected
	} else if data["postgres"] == true {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, data)
}
