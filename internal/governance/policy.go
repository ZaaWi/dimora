package governance

import (
	"context"
	"net/netip"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var Apps = []string{"botany", "inventory", "chores", "cassetto", "vitals", "sensors"}
var overlay = netip.MustParsePrefix("10.42.0.0/16")

type Rule struct {
	Label, Tier string
	Prefix      *netip.Prefix
	Start, End  *netip.Addr
}
type Policy struct {
	Guest   string
	Family  []string
	Rules   []Rule
	Members map[string][]string
}
type Decision struct {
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
					for _, a := range p.Family {
						if a != "vitals" && a != "cassetto" {
							d.Allowed = append(d.Allowed, a)
						}
					}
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
		d.Allowed = append([]string{}, p.Members[user]...)
		if admin {
			d.Allowed = append(append([]string{}, Apps...), "admin")
		}
	} else if d.Tier == "unknown_guest" && p.Guest == "deny_all" {
		d.Blocked = true
	}
	return d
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
	p := Policy{Members: map[string][]string{}}
	err := pgx.BeginTxFunc(ctx, c.DB, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT unknown_guest_mode,family_lan_default_apps FROM portal_network_policy WHERE id=1").Scan(&p.Guest, &p.Family); err != nil {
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
		rows, err = tx.Query(ctx, "SELECT user_id,array_agg(app_key ORDER BY app_key) FROM user_app_permissions WHERE allowed GROUP BY user_id")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var apps []string
			if err := rows.Scan(&id, &apps); err != nil {
				return err
			}
			p.Members[id] = apps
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
