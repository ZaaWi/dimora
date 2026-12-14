package governance

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var Apps = []string{"botany", "inventory", "chores", "cassetto", "vitals"}
var overlay = netip.MustParsePrefix("10.42.0.0/16")

type Rule struct {
	Label, Tier string
	Prefix      *netip.Prefix
	Start, End  *netip.Addr
}
type Policy struct {
	Guest     string
	Family    []string
	GuestApps []string
	Groups    map[string][]string
	Rules     []Rule
	Members   map[string][]string
}
type Decision struct {
	Groups       []string `json:"-"`
	ClientIP     string   `json:"client_ip"`
	NetworkLabel string   `json:"network_label"`
	Tier         string   `json:"tier"`
	Allowed      []string `json:"allowed_apps"`
	Warning      bool     `json:"ip_warning"`
	Blocked      bool     `json:"blocked"`
}

func (p Policy) Evaluate(ip netip.Addr, user string, authenticated, admin bool) Decision {
	d := Decision{Tier: "unknown_guest", Allowed: []string{}, Warning: !ip.IsValid() || overlay.Contains(ip)}
	if ip.IsValid() {
		d.ClientIP = ip.String()
	}
	if !d.Warning && ip.Is4() {
		for _, rule := range p.Rules {
			if (rule.Prefix != nil && rule.Prefix.Contains(ip)) || (rule.Start != nil && rule.End != nil && ip.Compare(*rule.Start) >= 0 && ip.Compare(*rule.End) <= 0) {
				d.NetworkLabel = rule.Label
				if rule.Tier == "family_lan" {
					d.Tier = "family_lan"
					d.Allowed = publicApps(p.Family)
				} else {
					d.Blocked = true
				}
				break
			}
		}
	}
	if authenticated {
		d.Tier = "authenticated_member"
		d.Blocked = false
		d.Groups = p.Groups[user]
		d.Allowed = append([]string{}, p.Members[user]...)
		if admin {
			d.Allowed = append(append([]string{}, Apps...), "admin")
		}
	} else if d.Tier == "unknown_guest" && p.Guest == "deny_all" {
		d.Blocked = true
	} else if !d.Blocked && !d.Warning && d.Tier == "unknown_guest" && p.Guest == "login_only" {
		d.Allowed = publicApps(p.GuestApps)
	}
	return d
}

func publicApps(keys []string) []string {
	out := []string{}
	for _, k := range keys {
		switch k {
		case "botany", "inventory", "chores":
			out = append(out, k)
		}
	}
	return out
}

type Provider interface {
	Load(context.Context) (Policy, error)
}
type Cache struct {
	DB      *pgxpool.Pool
	mu      sync.Mutex
	expires time.Time
	policy  Policy
}

func (c *Cache) Invalidate() { c.mu.Lock(); c.expires = time.Time{}; c.mu.Unlock() }
func (c *Cache) Load(ctx context.Context) (Policy, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().Before(c.expires) {
		return c.policy, nil
	}
	p := Policy{Groups: map[string][]string{}, Members: map[string][]string{}}
	err := pgx.BeginTxFunc(ctx, c.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT unknown_guest_mode,family_lan_default_apps,unknown_guest_apps FROM portal_network_policy WHERE id=1").Scan(&p.Guest, &p.Family, &p.GuestApps); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT label,tier,cidr,range_start,range_end FROM network_rules WHERE enabled ORDER BY priority,(tier='deny') DESC,id")
		if err != nil {
			return err
		}
		p.Rules, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Rule])
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `WITH grants AS (
 SELECT user_id,app_key FROM user_app_permissions WHERE allowed
 UNION
 SELECT user_id,app_key FROM user_group_members JOIN group_app_permissions USING(group_id) WHERE allowed
 )
 SELECT id, ARRAY(SELECT app_key FROM grants WHERE user_id=u.id ORDER BY app_key),
 ARRAY(SELECT group_id::text FROM user_group_members WHERE user_id=u.id)
 FROM users u WHERE NOT disabled`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var apps, groups []string
			if err := rows.Scan(&id, &apps, &groups); err != nil {
				return err
			}
			p.Members[id] = apps
			p.Groups[id] = groups
		}
		return rows.Err()
	})
	if err != nil {
		return Policy{}, err
	}
	c.policy = p
	c.expires = time.Now().Add(30 * time.Second)
	return p, nil
}
