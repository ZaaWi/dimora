package admin

import (
	"fmt"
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
	m.HandleFunc("PUT "+base+"rules/order", h.reorder)
	m.HandleFunc("PUT "+base+"permissions/{id}", h.permissions)
	m.HandleFunc("PUT "+base+"groups/{id}/permissions", h.permissions)
	for name, fn := range map[string]http.HandlerFunc{"groups": h.group, "rules": h.rule, "sensors": h.source} {
		m.HandleFunc("POST "+base+name, fn)
		m.HandleFunc("PUT "+base+name+"/{id}", fn)
		m.HandleFunc("DELETE "+base+name+"/{id}", fn)
	}
	m.HandleFunc("POST "+base+"sensors/test", h.source)
}

// Write the summary in the mutation transaction. Never log credentials or adapter configuration.
func (h *Handler) mutate(r *http.Request, action string, summary *string, fn func(pgx.Tx) error) error {
	ctx := r.Context()
	actor := auth.FromContext(ctx)
	return pgx.BeginFunc(ctx, h.db, func(tx pgx.Tx) error {
		if err := fn(tx); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO admin_audit_log(actor_user_id,actor_username,action,target,detail)
 SELECT id,username,$2,$3,$3 FROM users WHERE id=$1 AND is_admin AND NOT disabled FOR SHARE`, actor.UserID, action, *summary)
		if err == nil && tag.RowsAffected() != 1 {
			return protected
		}
		return err
	})
}
func (h *Handler) save(w http.ResponseWriter, r *http.Request, name string, fn func(pgx.Tx, *string, *string) error) {
	id := r.PathValue("id")
	if id != "" && !httpx.UUID(id) {
		httpx.Error(w, 400, "invalid ID")
		return
	}
	if name == "policy" {
		id = "1"
	}
	var summary string
	err := h.mutate(r, name+"."+strings.ToLower(r.Method), &summary, func(tx pgx.Tx) error { return fn(tx, &id, &summary) })
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]string{"id": id})
}
func (h *Handler) settings(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var policy map[string]any
	var rules, groups, locations []map[string]any
	err := h.db.QueryRow(ctx, `SELECT to_jsonb(p)-'id'-'updated_at',
 (SELECT coalesce(jsonb_agg(to_jsonb(n)-'created_at'-'updated_at' ORDER BY priority,(tier='deny') DESC,id),'[]') FROM network_rules n),
 (SELECT coalesce(jsonb_agg(jsonb_build_object('id',g.id,'name',g.name,'description',g.description,
 'user_ids',ARRAY(SELECT user_id FROM user_group_members WHERE group_id=g.id),
 'allowed_apps',ARRAY(SELECT app_key FROM group_app_permissions WHERE group_id=g.id AND allowed)) ORDER BY g.name),'[]') FROM user_groups g),
 (SELECT coalesce(jsonb_agg(jsonb_build_object('id',l.id,'name',l.name,'scope',w.kind) ORDER BY w.kind,l.name),'[]')
 FROM inventory_locations l JOIN workspaces w ON w.id=l.workspace_id WHERE w.kind='home' OR w.owner_id=$1)
 FROM portal_network_policy p WHERE id=1`, auth.FromContext(ctx).UserID).Scan(&policy, &rules, &groups, &locations)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	sources, err := h.Hub.Sources(ctx)
	if err != nil {
		httpx.StoreError(w, r, err)
		return
	}
	httpx.JSON(w, 200, map[string]any{"groups": groups, "locations": locations, "connection": auth.Current(ctx).Decision, "policy": policy, "rules": rules, "sensors": sources})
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
		GuestApps []string `json:"unknown_guest_apps"`
		Guest     string   `json:"unknown_guest_mode"`
		Family    []string `json:"family_lan_default_apps"`
		Member    []string `json:"new_member_default_apps"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	if !validApps(in.GuestApps) || slices.Contains(in.GuestApps, "vitals") || slices.Contains(in.GuestApps, "cassetto") || !validApps(in.Family) || !validApps(in.Member) || slices.Contains(in.Family, "vitals") || slices.Contains(in.Family, "cassetto") {
		httpx.Error(w, 400, "invalid app presets")
		return
	}
	h.save(w, r, "policy", func(tx pgx.Tx, id, summary *string) error {
		mode := "Login Required"
		if in.Guest == "deny_all" {
			mode = "Deny All"
		}
		*summary = fmt.Sprintf("Updated access policy (Trusted LAN %s, Unknown Guests %s / %s, new users %s)", appNames(in.Family), mode, appNames(in.GuestApps), appNames(in.Member))
		_, err := tx.Exec(r.Context(), `UPDATE portal_network_policy SET unknown_guest_mode=$1,family_lan_default_apps=$2,new_member_default_apps=$3,unknown_guest_apps=$4,updated_at=now() WHERE id=1`, in.Guest, in.Family, in.Member, in.GuestApps)
		return err
	})
}
func verb(r *http.Request) string {
	if r.Method == "POST" {
		return "Created"
	}
	return "Updated"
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
		if in.Kind == "ip" {
			in.Kind = "cidr"
			in.CIDR += "/32"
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
	h.save(w, r, "rule", func(tx pgx.Tx, id, summary *string) error {
		if r.Method == "DELETE" {
			var label string
			err := tx.QueryRow(ctx, "DELETE FROM network_rules WHERE id=$1 RETURNING label", *id).Scan(&label)
			*summary = fmt.Sprintf("Deleted network rule %q", label)
			return err
		}
		addr := in.CIDR
		if addr == "" {
			addr = in.Start + " – " + in.End
		}
		tier := "Trusted LAN"
		if in.Tier == "deny" {
			tier = "Deny"
		}
		if !in.Enabled {
			tier += " disabled"
		}
		*summary = fmt.Sprintf("%s network rule %q (%s → %s, priority %d)", verb(r), in.Label, addr, tier, in.Priority)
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
		if (s.Linked == "inventory") != (s.Location != "") {
			httpx.Error(w, 400, "select a location for Inventory only")
			return
		}
		for _, u := range slices.Concat(s.Users, s.Groups) {
			if !httpx.UUID(u) {
				httpx.Error(w, 400, "invalid member")
				return
			}
		}
	}
	h.save(w, r, "sensor", func(tx pgx.Tx, id, summary *string) error {
		if r.Method == "DELETE" {
			var label string
			err := tx.QueryRow(ctx, "DELETE FROM sensor_sources WHERE id=$1 RETURNING label", *id).Scan(&label)
			*summary = fmt.Sprintf("Deleted sensor %q", label)
			return err
		}
		if s.Location != "" {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT FROM inventory_locations l JOIN workspaces w ON l.workspace_id=w.id WHERE l.id=$1 AND (w.kind='home' OR w.owner_id=$2))`, s.Location, auth.FromContext(ctx).UserID).Scan(&ok); err != nil {
				return err
			}
			if !ok {
				return pgx.ErrNoRows
			}
		}
		*summary = fmt.Sprintf("%s sensor %q in %q", verb(r), s.Label, s.Room)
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
		if _, err := tx.Exec(ctx, "DELETE FROM sensor_source_groups WHERE source_id=$1", *id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO sensor_source_groups SELECT $1,g::uuid FROM unnest($2::text[]) g", *id, s.Groups); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO sensor_source_users SELECT $1,u::uuid FROM unnest($2::text[]) u", *id, s.Users)
		return err
	})
}
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	data := map[string]any{"build": h.Build, "connection": auth.Current(ctx).Decision, "postgres": h.db.Ping(ctx) == nil, "pimix": h.Hub.Climate.Healthy(ctx)}
	if h.Redis != nil {
		data["redis"] = h.Redis.Healthy(ctx)
	}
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

// Renumber the complete ordered set atomically, including disabled rules and ties.
func (h *Handler) reorder(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IDs []string `json:"ids"`
	}
	if !httpx.Decode(w, r, &in) {
		return
	}
	seen := map[string]bool{}
	for _, id := range in.IDs {
		if !httpx.UUID(id) || seen[strings.ToLower(id)] {
			httpx.Error(w, 400, "invalid rule order")
			return
		}
		seen[strings.ToLower(id)] = true
	}
	ctx := r.Context()
	h.save(w, r, "order", func(tx pgx.Tx, id, summary *string) error {
		if _, err := tx.Exec(ctx, "LOCK TABLE network_rules IN SHARE ROW EXCLUSIVE MODE"); err != nil {
			return err
		}
		var labels []string
		err := tx.QueryRow(ctx, `WITH ordered AS (
 UPDATE network_rules n SET priority=i.pos*10,updated_at=now()
 FROM unnest($1::text[]) WITH ORDINALITY i(id,pos)
 WHERE n.id=i.id::uuid RETURNING n.label,n.priority)
 SELECT array_agg(label ORDER BY priority) FROM ordered
 HAVING count(*)=(SELECT count(*) FROM network_rules) AND count(*)=cardinality($1::text[])`, in.IDs).Scan(&labels)
		*summary = "Reordered network rules (" + strings.Join(labels, ", ") + ")"
		return err
	})
}
