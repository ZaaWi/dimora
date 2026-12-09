package config

import (
	"net/url"
	"testing"
)

func TestLoadDatabaseAndPersonalSettings(t *testing.T) {
	t.Setenv("DATABASE_URL", "")
	t.Setenv("PORT", "8089")
	t.Setenv("PUBLIC_ORIGIN", "")
	t.Setenv("BIND_HOST", "127.0.0.1")
	t.Setenv("PERSONAL_ENABLED", "true")
	t.Setenv("PG_HOST", "2001:db8::1")
	t.Setenv("PG_PORT", "5433")
	t.Setenv("PG_USER", "home_keep")
	t.Setenv("PG_DB", "home_keep")
	t.Setenv("PG_PASSWORD", "a:b@c/d?#")
	t.Setenv("PG_SSLMODE", "require")
	t.Setenv("IOT_API_URL", "http://example.test:8080/")
	t.Setenv("REDIS_ADDR", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	password, _ := u.User.Password()
	if u.Host != "[2001:db8::1]:5433" || password != "a:b@c/d?#" || u.Query().Get("sslmode") != "require" {
		t.Errorf("database address or credentials encoded incorrectly")
	}
	if !cfg.PersonalEnabled || cfg.ListenAddr != "127.0.0.1:8089" ||
		cfg.PublicOrigin != "http://localhost:8089" || cfg.PublicHost != "localhost:8089" ||
		cfg.IoTURL.String() != "http://example.test:8080" || cfg.RedisAddr != "" {
		t.Error("unexpected listener, cache or origin configuration")
	}

	t.Setenv("BIND_HOST", "0.0.0.0")
	t.Setenv("PUBLIC_ORIGIN", "http://home-keep.pi")
	if _, err := Load(); err == nil {
		t.Error("allowed Personal mode over non-loopback HTTP")
	}
	t.Setenv("PUBLIC_ORIGIN", "https://home-keep.pi")
	if _, err := Load(); err != nil {
		t.Errorf("rejected HTTPS Personal mode: %v", err)
	}

	// Plain-HTTP LAN use is an explicit opt-in.
	t.Setenv("PUBLIC_ORIGIN", "http://home-keep.pi")
	t.Setenv("PERSONAL_ALLOW_INSECURE_HTTP", "true")
	cfg, err = Load()
	if err != nil || !cfg.AllowInsecureHTTP {
		t.Errorf("rejected explicit insecure LAN opt-in: %v", err)
	}
}

func TestDeploymentSecretSettings(t *testing.T) {
	const dsn = "postgres://home_keep:example@postgres.database.svc.cluster.local:5432/home_keep?sslmode=disable"
	const secret = "a session key just for config tests"
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("PG_PORT", "ignored with DATABASE_URL")
	t.Setenv("SESSION_SECRET", secret)
	cfg, err := Load()
	if err != nil || cfg.DatabaseURL != dsn || cfg.SessionSecret != secret {
		t.Fatalf("deployment secret settings were not loaded: %v", err)
	}
	t.Setenv("SESSION_SECRET", "short")
	if _, err := Load(); err == nil {
		t.Fatal("accepted a short session key")
	}
}

func TestAdminAccountSettings(t *testing.T) {
	t.Setenv("PERSONAL_ENABLED", "true")
	t.Setenv("PUBLIC_ORIGIN", "https://home-keep.pi")
	t.Setenv("HOME_KEEP_ADMIN_USER", " Zawi ")
	t.Setenv("HOME_KEEP_ADMIN_PASS", "a long enough password")
	cfg, err := Load()
	if err != nil || cfg.AdminUser != "zawi" || cfg.AdminPassword != "a long enough password" {
		t.Fatalf("admin settings not loaded: %+v %v", cfg, err)
	}
	t.Setenv("HOME_KEEP_ADMIN_PASS", "short")
	if _, err := Load(); err == nil {
		t.Error("accepted a short admin password")
	}
	t.Setenv("HOME_KEEP_ADMIN_PASS", "")
	if _, err := Load(); err == nil {
		t.Error("accepted an admin user without a password")
	}
}

func TestPublicOriginAliasesMatchScheme(t *testing.T) {
	t.Setenv("PUBLIC_ORIGIN", "https://dimora.pi")
	t.Setenv("PUBLIC_ORIGIN_ALIASES", "https://home-keep.pi/")
	cfg, err := Load()
	if err != nil || len(cfg.PublicOriginAliases) != 1 || cfg.PublicOriginAliases[0].String() != "https://home-keep.pi" {
		t.Fatalf("unexpected aliases: %v, %v", cfg.PublicOriginAliases, err)
	}
	t.Setenv("PUBLIC_ORIGIN_ALIASES", "http://home-keep.pi")
	if _, err := Load(); err == nil {
		t.Fatal("accepted a public alias with a different scheme")
	}
}
