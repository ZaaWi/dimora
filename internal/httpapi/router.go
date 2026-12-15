package httpapi

import (
	"context"

	"io/fs"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"home-keep/internal/admin"
	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/cassetto"
	"home-keep/internal/chores"
	"home-keep/internal/governance"
	"home-keep/internal/httpx"
	"home-keep/internal/inventory"
	"home-keep/internal/vitals"
)

type Options struct {
	DB                  *pgxpool.Pool
	Policy              governance.Provider
	TrustedProxyCIDRs   []netip.Prefix
	Sensors             interface{ Register(*http.ServeMux) }
	Admin               *admin.Handler
	Cassetto            *cassetto.Handler
	Build               string
	PublicOrigin        string
	PublicHost          string
	PublicOriginAliases []*url.URL
	CheckReady          func(context.Context) error
	// Static is the built SPA; nil serves no web interface.
	Static fs.FS
	// AlertHosts are extra Host values accepted for GET /api/alerts, such as the
	// in-cluster Service name used by pollers.
	AlertHosts []string
}

func New(options Options, accounts *auth.Handler, plants *botany.Handler, supplies *inventory.Handler,
	tasks *chores.Handler, health *vitals.Handler) http.Handler {
	domains := http.NewServeMux()
	if options.DB != nil {
		registerCounts(domains, options.DB)
	}
	plants.RegisterRoutes(domains)
	supplies.RegisterRoutes(domains)
	tasks.RegisterRoutes(domains)
	health.RegisterRoutes(domains)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), time.Second)
		defer cancel()
		if err := options.CheckReady(ctx); err != nil {
			httpx.Error(w, http.StatusServiceUnavailable, "PostgreSQL unavailable")
			return
		}
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "ready"})
	})

	api := http.NewServeMux()
	accounts.RegisterRoutes(api)
	if options.Admin != nil {
		api.Handle("/api/v1/admin/", accounts.RequireAdmin(auth.RequireApp("admin", options.Admin.Routes())))
	}
	if options.Cassetto != nil {
		options.Cassetto.Register(api, accounts)
		tasks.ExtraAlerts = options.Cassetto.Alerts
	}
	if options.Sensors != nil {
		options.Sensors.Register(domains)
		// History resolves its app from the stored attachment.
		api.Handle("/api/v1/sensors/", accounts.Workspace(domains))
	}
	for _, key := range []string{"botany", "inventory", "chores", "vitals"} {
		api.Handle("/api/v1/"+key+"/", accounts.Workspace(auth.RequireApp(key, domains)))
	}
	api.HandleFunc("GET /api/alerts", tasks.Alerts)
	mux.Handle("/api/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		allowedOrigin := options.PublicOrigin
		internal := options.Cassetto != nil && options.Cassetto.OpsHost(r)
		allowedHost := internal || strings.EqualFold(r.Host, options.PublicHost) || alertHost(r, options.AlertHosts)
		if !allowedHost {
			for _, alias := range options.PublicOriginAliases {
				if strings.EqualFold(r.Host, alias.Host) {
					allowedOrigin = alias.String()
					allowedHost = true
					break
				}
			}
		}
		if !allowedHost {
			httpx.Error(w, http.StatusMisdirectedRequest, "unexpected host")
			return
		}
		if origin := r.Header.Get("Origin"); (origin != "" && origin != allowedOrigin) ||
			len(r.Header.Values("Origin")) > 1 || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
			httpx.Error(w, http.StatusForbidden, "cross-origin API requests are disabled")
			return
		}
		if !internal && strings.HasPrefix(options.PublicOrigin, "https://") && r.TLS == nil &&
			(len(r.Header.Values("X-Forwarded-Proto")) != 1 || r.Header.Get("X-Forwarded-Proto") != "https") {
			httpx.Error(w, http.StatusForbidden, "HTTPS required")
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/") {
			var policy governance.Policy
			if cache, ok := options.Policy.(*governance.Cache); ok && r.Method != "GET" && (strings.HasPrefix(r.URL.Path, "/api/v1/admin/") || r.URL.Path == "/api/v1/auth/register") {
				defer cache.Invalidate()
			}
			if options.Policy != nil {
				ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
				var err error
				policy, err = options.Policy.Load(ctx)
				cancel()
				if err != nil {
					httpx.StoreError(w, r, err)
					return
				}
			}
			r = auth.WithNetwork(r, clientIP(r, options.TrustedProxyCIDRs), policy)
		}
		if options.Cassetto != nil && cassetto.Streaming(r) {
			controller := http.NewResponseController(w)
			// A socket read timeout cancels the request context even when the
			// body is empty. Only uploads renew an idle deadline while streaming.
			if cassetto.IsUpload(r) {
				_ = controller.SetReadDeadline(time.Now().Add(cassetto.UploadIdleTimeout))
			} else {
				_ = controller.SetReadDeadline(time.Time{})
			}
			_ = controller.SetWriteDeadline(time.Time{})
			api.ServeHTTP(w, r)
			return
		}
		timeout := 8 * time.Second
		if r.URL.Path == "/api/v1/auth/password" {
			// Verification and replacement each require a full bcrypt operation.
			timeout = 12 * time.Second
		}
		ctx, cancel := context.WithTimeout(r.Context(), timeout)
		defer cancel()
		api.ServeHTTP(w, r.WithContext(ctx))
	}))

	if options.Static != nil {
		mux.Handle("/", spa(options.Static))
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-HomeKeep-Build", options.Build)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		mux.ServeHTTP(w, r)
	})
}

// alertHost admits in-cluster pollers on their Service host, for the alert feed only.
func alertHost(r *http.Request, hosts []string) bool {
	if r.URL.Path != "/api/alerts" {
		return false
	}
	for _, host := range hosts {
		if strings.EqualFold(r.Host, host) {
			return true
		}
	}
	return false
}

// Only the immediate socket peer establishes trust. Never follow an
// untrusted hop further left, even if the prefix looks like a trusted IP.
func clientIP(r *http.Request, proxies []netip.Prefix) netip.Addr {
	var invalid netip.Addr
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return invalid
	}
	trusted := func(a netip.Addr) bool {
		for _, p := range proxies {
			if p.Contains(a) {
				return true
			}
		}
		return false
	}
	ip := peer.Addr().Unmap()
	if !trusted(ip) {
		return ip
	}
	parse := func(s string) netip.Addr {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || a.Zone() != "" {
			return invalid
		}
		return a.Unmap()
	}
	real := r.Header.Values("X-Real-IP")
	if len(real) > 1 {
		return invalid
	}
	chain := r.Header.Values("X-Forwarded-For")
	if len(chain) == 0 {
		if len(real) == 1 {
			return parse(real[0])
		}
		return ip
	}
	hops := strings.Split(strings.Join(chain, ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		ip = parse(hops[i])
		if !ip.IsValid() {
			return invalid
		}
		if !trusted(ip) {
			break
		}
	}
	if len(real) == 1 && parse(real[0]) != ip {
		return invalid
	}
	if trusted(ip) && !netip.MustParsePrefix("10.42.0.0/16").Contains(ip) {
		return invalid
	}
	return ip
}
