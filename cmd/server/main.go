// Snip: a URL shortener. One binary serves the JSON API, the short-link
// redirects, and the embedded web UI, backed by Postgres.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"snip/internal/analytics"
	"snip/internal/auth"
	"snip/internal/cache"
	"snip/internal/config"
	"snip/internal/httpapi"
	"snip/internal/store"
	"snip/internal/webui"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	st, err := store.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer st.Close()

	if err := st.Migrate(ctx); err != nil {
		return err
	}
	slog.Info("database ready")

	// Keep next month's click partition pre-created while the server runs.
	go func() {
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := st.EnsurePartitions(ctx); err != nil {
					slog.Error("ensuring click partitions", "err", err)
				}
			}
		}
	}()

	linkCache := cache.New(10_000, time.Minute, st.GetLinkByCode)
	recorder := analytics.New(st, func(codes []string) {
		for _, code := range codes {
			linkCache.Invalidate(code)
		}
	})

	// Left as a nil interface when accounts are off.
	var users httpapi.Authenticator
	if cfg.ClerkPublishableKey != "" {
		// The verifier outlives requests, so it gets the process context.
		clerk, err := auth.NewClerk(context.Background(), cfg.ClerkPublishableKey, cfg.BaseURL)
		if err != nil {
			return fmt.Errorf("NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY: %w", err)
		}
		users = clerk
	} else {
		slog.Warn("accounts are off: anyone can create links (NEXT_PUBLIC_CLERK_PUBLISHABLE_KEY is not set)")
	}

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           httpapi.New(cfg, st, linkCache, recorder, webui.FS(), users).Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	errc := make(chan error, 1)
	go func() {
		slog.Info("listening", "addr", srv.Addr, "base_url", cfg.BaseURL)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}

	slog.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		slog.Warn("shutdown", "err", err)
	}
	// Flush buffered click events before exiting.
	recorder.Close()
	return nil
}
