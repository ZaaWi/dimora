package auth

import (
	"context"
	"net/http"
	"net/netip"
	"slices"

	"home-keep/internal/governance"
	"home-keep/internal/httpx"
)

type Caller struct {
	Authenticated bool       `json:"authenticated"`
	User          *Principal `json:"user"`
	governance.Decision
}
type callerKey struct{}
type networkKey struct{}
type network struct {
	ip     netip.Addr
	policy governance.Policy
}

func Current(ctx context.Context) Caller { c, _ := ctx.Value(callerKey{}).(Caller); return c }
func WithNetwork(r *http.Request, ip netip.Addr, p governance.Policy) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), networkKey{}, network{ip, p}))
}
func caller(ctx context.Context, ws Workspace) Caller {
	n, _ := ctx.Value(networkKey{}).(network)
	c := Caller{Authenticated: ws.Kind == Personal}
	if c.Authenticated {
		c.User = &Principal{ws.DisplayName, ws.IsAdmin, ws.UserID, ws.Username}
	}
	c.Decision = n.policy.Evaluate(n.ip, ws.UserID, c.Authenticated, ws.IsAdmin)
	return c
}
func RequireApp(app string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := Current(r.Context())
		if !c.Authenticated && (app == "cassetto" || app == "vitals") {
			unauthorized(w)
			return
		}
		if !slices.Contains(c.Allowed, app) {
			httpx.Error(w, 403, "app access denied")
			return
		}
		next.ServeHTTP(w, r)
	})
}
