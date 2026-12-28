// Command server runs the Corkboard HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/api"
	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/database"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/email"
	"github.com/samirahafezi/corkboard/api/internal/ratelimit"
)

const (
	defaultPort = "8080"

	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 10 * time.Second
	idleTimeout       = 60 * time.Second

	shutdownTimeout = 10 * time.Second

	// Each IP address can request this many sign-in links per window.
	magicLinkRequestsPerIP = 10
	magicLinkRateWindow    = 15 * time.Minute
)

func main() {
	if err := run(); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// run starts the server and blocks until it fails or receives a stop signal.
func run() error {
	port := os.Getenv("PORT")
	if port == "" {
		port = defaultPort
	}

	appURL, err := parseAppURL(os.Getenv("APP_URL"))
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := database.Connect(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	// Deferred calls run in reverse order, so the pool closes after the
	// server has finished shutting down.
	defer pool.Close()

	authService := &auth.Service{
		Pool:   pool,
		Sender: email.LogSender{},
		Now:    time.Now,
		AppURL: appURL.String(),
	}
	slog.Warn("emails are written to the log, not sent")

	server := api.Server{Auth: authService, Queries: db.New(pool), SecureCookies: appURL.Scheme == "https"}
	handler, err := api.NewHandler(server, api.Options{
		Sessions:         authService,
		MagicLinkLimiter: ratelimit.New(magicLinkRequestsPerIP, magicLinkRateWindow, time.Now),
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           handler,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
	}

	// The buffer lets the goroutine send and exit even if nothing is receiving.
	serveErr := make(chan error, 1)
	go func() {
		slog.Info("server listening", "port", port)
		serveErr <- srv.ListenAndServe()
	}()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
		slog.Info("shutting down")
	}

	// The signal context is already canceled, so shutdown needs a fresh one.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutting down: %w", err)
	}

	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serving: %w", err)
	}

	slog.Info("server stopped cleanly")
	return nil
}

// parseAppURL checks APP_URL, the address the web app is served from, such
// as http://localhost:5173. Sign-in links point there, and the session cookie
// is marked Secure when it uses https.
func parseAppURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, errors.New("APP_URL is not set: copy .env.example to .env, or set it in the environment")
	}
	u, err := url.Parse(strings.TrimSuffix(raw, "/"))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" {
		return nil, fmt.Errorf("APP_URL must look like https://corkboard.example, got %q", raw)
	}
	return u, nil
}
