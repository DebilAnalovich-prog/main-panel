// Command main-panel is a transparent Telegram relay with a small admin panel.
//
// The data plane passes TLS for the Telegram host through to Telegram, so bots
// keep validating Telegram's own certificate and never learn about the relay.
// Webhook hosts are terminated and forwarded to each bot's upstream.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/DebilAnalovich-prog/main-panel/internal/admin"
	"github.com/DebilAnalovich-prog/main-panel/internal/auth"
	"github.com/DebilAnalovich-prog/main-panel/internal/config"
	"github.com/DebilAnalovich-prog/main-panel/internal/edge"
	"github.com/DebilAnalovich-prog/main-panel/internal/secret"
	"github.com/DebilAnalovich-prog/main-panel/internal/store"
	"github.com/DebilAnalovich-prog/main-panel/internal/tg"
	"github.com/DebilAnalovich-prog/main-panel/internal/webhook"
)

func main() {
	if err := run(); err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("main-panel stopped", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	log := newLogger(cfg.LogLevel)
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := store.Open(ctx, cfg.DBPath)
	if err != nil {
		return err
	}
	defer db.Close()

	box, err := secret.New(cfg.SecretKey)
	if err != nil {
		return err
	}

	if err := bootstrapAdmin(ctx, cfg, db, log); err != nil {
		return err
	}

	client := tg.New(cfg)
	adminSrv, err := admin.New(cfg, db, box, client, log)
	if err != nil {
		return err
	}
	webhookSrv := webhook.New(cfg, db, log)
	certs, err := edge.NewCertManager(cfg, db, log)
	if err != nil {
		return err
	}
	edgeSrv := edge.New(cfg, db, log, certs, adminSrv, webhookSrv)

	var localAdmin *http.Server
	if cfg.AdminListen != "" {
		if err := requireLoopback(cfg.AdminListen); err != nil {
			return err
		}
		localAdmin = &http.Server{
			Addr:              cfg.AdminListen,
			Handler:           adminSrv,
			ReadHeaderTimeout: 10 * time.Second,
			ReadTimeout:       30 * time.Second,
			WriteTimeout:      30 * time.Second,
			MaxHeaderBytes:    16 << 10,
		}
		go func() {
			log.Warn("admin panel on loopback without TLS", "addr", cfg.AdminListen)
			if err := localAdmin.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				log.Error("local admin listener", "err", err)
			}
		}()
	}

	go janitor(ctx, db, log)

	log.Info("main-panel starting",
		"listen", cfg.Listen,
		"telegram", cfg.TelegramHost,
		"admin_host", cfg.AdminHost,
		"admin_listen", cfg.AdminListen,
		"allow_cidrs", len(cfg.AllowCIDRs),
		"telegram_pinned", len(cfg.TelegramIPs),
	)
	err = edgeSrv.Run(ctx)

	if localAdmin != nil {
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = localAdmin.Shutdown(shutdown)
	}
	return err
}

func bootstrapAdmin(ctx context.Context, cfg config.Config, db *store.DB, log *slog.Logger) error {
	n, err := db.CountAdmins(ctx)
	if err != nil {
		return fmt.Errorf("count admins: %w", err)
	}
	if n > 0 {
		return nil
	}
	if cfg.AdminPassword == "" {
		return errors.New("first run: set MP_ADMIN_PASSWORD (min 12 chars) to create the admin account")
	}
	hash, err := auth.HashPassword(cfg.AdminPassword)
	if err != nil {
		return fmt.Errorf("admin password: %w", err)
	}
	if _, err := db.CreateAdmin(ctx, "admin", hash); err != nil {
		return fmt.Errorf("create admin: %w", err)
	}
	log.Warn("created the first admin account; MP_ADMIN_PASSWORD is now ignored", "login", "admin")
	return nil
}

func janitor(ctx context.Context, db *store.DB, log *slog.Logger) {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := db.DeleteExpiredSessions(ctx); err != nil {
				log.Warn("prune sessions", "err", err)
			}
			if err := db.PruneEvents(ctx, 5000); err != nil {
				log.Warn("prune events", "err", err)
			}
		}
	}
}

func requireLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("MP_ADMIN_LISTEN: %w", err)
	}
	if host == "" {
		return errors.New("MP_ADMIN_LISTEN must bind to loopback, not all interfaces")
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !ip.IsLoopback() {
		return fmt.Errorf("MP_ADMIN_LISTEN must bind to loopback (127.0.0.1 or ::1), got %q", host)
	}
	return nil
}

func newLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch level {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}
