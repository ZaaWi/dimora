package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

var adminUserPattern = regexp.MustCompile(`^[a-z0-9_]{3,32}$`)

type Config struct {
	TrustedProxyCIDRs         []netip.Prefix
	ListenAddr                string
	DatabaseURL               string
	RedisAddr                 string
	RedisUser                 string
	RedisPassword             string
	IoTURL                    *url.URL
	PublicOrigin              string
	PublicHost                string
	PublicOriginAliases       []*url.URL
	PersonalEnabled           bool
	PublicRegistrationEnabled bool
	// AllowInsecureHTTP lets Personal mode run on a plain-HTTP LAN origin. Bearer
	// tokens and passwords then travel unencrypted, so it must be chosen explicitly.
	AllowInsecureHTTP bool
	// AlertHosts are extra Host headers accepted for GET /api/alerts (ALERT_HOSTS, comma separated).
	AlertHosts    []string
	AdminUser     string
	AdminPassword string
	SessionSecret string
}

func Load() (Config, error) {
	port, err := portEnv("PORT", "8080")
	if err != nil {
		return Config{}, err
	}
	dsn, err := databaseURL()
	if err != nil {
		return Config{}, err
	}

	iotURL, err := httpURL("IOT_API_URL", "http://api-server:8080")
	if err != nil {
		return Config{}, err
	}
	origin, err := httpURL("PUBLIC_ORIGIN", "http://localhost:"+port)
	if err != nil {
		return Config{}, err
	}
	aliases := []*url.URL{}
	for _, raw := range splitList(os.Getenv("PUBLIC_ORIGIN_ALIASES")) {
		alias, err := parseOrigin(raw)
		if err != nil || alias.Scheme != origin.Scheme {
			return Config{}, errors.New("PUBLIC_ORIGIN_ALIASES must contain origins with the same scheme as PUBLIC_ORIGIN")
		}
		aliases = append(aliases, alias)
	}
	personal, err := strconv.ParseBool(env("PERSONAL_ENABLED", "false"))
	if err != nil {
		return Config{}, errors.New("PERSONAL_ENABLED must be a boolean")
	}
	registration, err := strconv.ParseBool(env("PUBLIC_REGISTRATION_ENABLED", "false"))
	if err != nil {
		return Config{}, errors.New("PUBLIC_REGISTRATION_ENABLED must be a boolean")
	}
	insecure, err := strconv.ParseBool(env("PERSONAL_ALLOW_INSECURE_HTTP", "false"))
	if err != nil {
		return Config{}, errors.New("PERSONAL_ALLOW_INSECURE_HTTP must be a boolean")
	}
	adminUser := strings.ToLower(strings.TrimSpace(os.Getenv("HOME_KEEP_ADMIN_USER")))
	adminPass := os.Getenv("HOME_KEEP_ADMIN_PASS")
	sessionSecret := os.Getenv("SESSION_SECRET")
	if sessionSecret != "" && len(sessionSecret) < 32 {
		return Config{}, errors.New("SESSION_SECRET must be at least 32 bytes")
	}
	if (adminUser == "") != (adminPass == "") {
		return Config{}, errors.New("HOME_KEEP_ADMIN_USER and HOME_KEEP_ADMIN_PASS must be set together")
	}
	if adminUser != "" {
		if !personal {
			return Config{}, errors.New("an admin account requires PERSONAL_ENABLED")
		}
		if !adminUserPattern.MatchString(adminUser) || len(adminPass) < 12 || len(adminPass) > 72 {
			return Config{}, errors.New("admin username must be 3–32 letters, digits or underscores and password 12–72 bytes")
		}
	}
	bindHost := env("BIND_HOST", "127.0.0.1")
	if personal && origin.Scheme != "https" && !insecure {
		ip := net.ParseIP(bindHost)
		publicIP := net.ParseIP(origin.Hostname())
		loopbackOrigin := origin.Hostname() == "localhost" || (publicIP != nil && publicIP.IsLoopback())
		if ip == nil || !ip.IsLoopback() || !loopbackOrigin {
			return Config{}, errors.New("Personal mode requires an HTTPS origin or a loopback listener and origin (or PERSONAL_ALLOW_INSECURE_HTTP=true for a trusted LAN)")
		}
	}

	var proxies []netip.Prefix
	for _, raw := range splitList(os.Getenv("TRUSTED_PROXY_CIDRS")) {
		p, err := netip.ParsePrefix(raw)
		if err != nil {
			return Config{}, errors.New("invalid TRUSTED_PROXY_CIDRS")
		}
		proxies = append(proxies, p)
	}
	return Config{
		TrustedProxyCIDRs:         proxies,
		ListenAddr:                net.JoinHostPort(bindHost, port),
		DatabaseURL:               dsn,
		RedisAddr:                 os.Getenv("REDIS_ADDR"),
		RedisUser:                 env("REDIS_USER", "home-keep"),
		RedisPassword:             os.Getenv("REDIS_PASSWORD"),
		IoTURL:                    iotURL,
		PublicOrigin:              origin.String(),
		PublicHost:                origin.Host,
		PublicOriginAliases:       aliases,
		PersonalEnabled:           personal,
		PublicRegistrationEnabled: registration,

		AllowInsecureHTTP: insecure,
		AlertHosts:        splitList(os.Getenv("ALERT_HOSTS")),
		AdminUser:         adminUser,
		AdminPassword:     adminPass,
		SessionSecret:     sessionSecret,
	}, nil
}

func databaseURL() (string, error) {
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		return dsn, nil
	}
	port, err := portEnv("PG_PORT", "5432")
	if err != nil {
		return "", err
	}
	sslMode := env("PG_SSLMODE", "disable")
	switch sslMode {
	case "disable", "allow", "prefer", "require", "verify-ca", "verify-full":
	default:
		return "", errors.New("invalid PG_SSLMODE")
	}
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(env("PG_USER", "home_keep"), os.Getenv("PG_PASSWORD")),
		Host:     net.JoinHostPort(env("PG_HOST", "127.0.0.1"), port),
		Path:     "/" + env("PG_DB", "home_keep"),
		RawQuery: url.Values{"sslmode": {sslMode}}.Encode(),
	}
	return u.String(), nil
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func portEnv(key, fallback string) (string, error) {
	value := env(key, fallback)
	port, err := strconv.Atoi(value)
	if err != nil || port < 1 || port > 65535 {
		return "", fmt.Errorf("%s must be a port between 1 and 65535", key)
	}
	return strconv.Itoa(port), nil
}

func httpURL(key, fallback string) (*url.URL, error) {
	u, err := parseOrigin(env(key, fallback))
	if err != nil {
		return nil, fmt.Errorf("%s must be an HTTP(S) origin", key)
	}
	return u, nil
}

func parseOrigin(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" ||
		u.Path != "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("invalid HTTP(S) origin")
	}
	return u, nil
}

func splitList(value string) []string {
	var out []string
	for _, part := range strings.Split(value, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}
