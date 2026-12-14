package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"home-keep/internal/admin"
	"home-keep/internal/auth"
	"home-keep/internal/botany"
	"home-keep/internal/cache"
	"home-keep/internal/cassetto"
	"home-keep/internal/chores"
	"home-keep/internal/config"
	"home-keep/internal/db"
	"home-keep/internal/governance"
	"home-keep/internal/httpapi"
	"home-keep/internal/inventory"
	"home-keep/internal/sensors"
	"home-keep/internal/vitals"
	"home-keep/web"
)

var build = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("Dimora stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, slog.Default())
	if err != nil {
		return err
	}
	defer pool.Close()

	redis := cache.NewRedis(cfg.RedisAddr, cfg.RedisUser, cfg.RedisPassword)
	defer redis.Close()

	accounts, err := auth.NewStore(pool, cfg.SessionSecret)
	if err != nil {
		return err
	}
	if cfg.AdminUser != "" {
		created, err := accounts.EnsureAdmin(ctx, cfg.AdminUser, cfg.AdminPassword)
		if err != nil {
			return err
		}
		slog.Info("Bootstrap account checked", "username", cfg.AdminUser, "created", created)
	}
	climate := botany.NewClimateClient(cfg.IoTURL, redis)
	vault, err := cassetto.New(ctx, pool, cfg.SessionSecret)
	if err != nil {
		return err
	}
	hub := &sensors.Hub{DB: pool, Climate: climate}
	control := admin.New(pool, vault.RemoveWorkspace)
	control.Hub, control.Redis, control.Disk, control.Build = hub, redis, vault.Disk, build
	handler := httpapi.New(httpapi.Options{DB: pool, Cassetto: vault, Admin: control, Policy: &governance.Cache{DB: pool}, TrustedProxyCIDRs: cfg.TrustedProxyCIDRs, Sensors: hub,
		Build: build, PublicOrigin: cfg.PublicOrigin, PublicHost: cfg.PublicHost, CheckReady: pool.Ping,
		Static: web.Dist(), AlertHosts: cfg.AlertHosts, PublicOriginAliases: cfg.PublicOriginAliases,
	}, auth.NewHandler(accounts, cfg.PersonalEnabled).PublicRegistration(cfg.PublicRegistrationEnabled), botany.NewHandler(botany.NewStore(pool), climate),
		inventory.NewHandler(inventory.NewStore(pool)), chores.NewHandler(chores.NewStore(pool)),
		vitals.NewHandler(vitals.NewStore(pool)))

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      12 * time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    16 << 10,
	}
	errs := make(chan error, 1)
	go func() {
		slog.Info("Dimora listening", "address", cfg.ListenAddr, "build", build)
		errs <- server.ListenAndServe()
	}()

	select {
	case err := <-errs:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		err := server.Shutdown(shutdownCtx)
		if err != nil {
			_ = server.Close()
		}
		return err
	}
}
