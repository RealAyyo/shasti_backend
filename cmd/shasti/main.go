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

	"github.com/RealAyyo/shasti_backend/internal/admin"
	"github.com/RealAyyo/shasti_backend/internal/api"
	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/db"
	"github.com/RealAyyo/shasti_backend/internal/push"
	"github.com/RealAyyo/shasti_backend/internal/realtime"
	"github.com/jackc/pgx/v5/pgxpool"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "healthcheck" {
		if err := healthcheck("http://127.0.0.1:8080"); err != nil {
			slog.Error("readiness check failed", "error", err)
			os.Exit(1)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("server stopped", "error", err)
		os.Exit(1)
	}
}

// The production image contains only the server binary and CA certificates.
func healthcheck(baseURL string) error {
	client := http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	response, err := client.Get(baseURL + "/health")
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		return errors.New(response.Status)
	}
	return nil
}

func run(parent context.Context) error {
	url := os.Getenv("DATABASE_URL")
	key := os.Getenv("CENTRIFUGO_API_KEY")
	secret := os.Getenv("CENTRIFUGO_SECRET")
	apiURL := os.Getenv("CENTRIFUGO_URL")
	if url == "" || key == "" || len(secret) < 32 || key == secret || apiURL == "" {
		return errors.New("set DATABASE_URL, CENTRIFUGO_URL, CENTRIFUGO_API_KEY and a distinct CENTRIFUGO_SECRET of at least 32 bytes")
	}
	addr := os.Getenv("HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	conf, err := pgxpool.ParseConfig(url)
	if err != nil {
		return errors.New("invalid database configuration")
	}
	conf.MaxConns = 24
	conf.ConnConfig.ConnectTimeout = 5 * time.Second
	pool, err := pgxpool.NewWithConfig(parent, conf)
	if err != nil {
		return err
	}
	defer pool.Close()
	if err := db.Migrate(parent, pool); err != nil {
		return err
	}

	var mailer auth.Mailer
	if smtp := os.Getenv("SMTP_ADDR"); smtp != "" {
		mailer = auth.SMTP{
			Addr: smtp, From: os.Getenv("SMTP_FROM"),
			Username: os.Getenv("SMTP_USERNAME"), Password: os.Getenv("SMTP_PASSWORD"),
			AllowPlaintext: os.Getenv("SMTP_ALLOW_PLAINTEXT") == "true",
		}
	} else {
		slog.Warn("SMTP_ADDR unset, email login unavailable")
	}
	// Reserve connections for clocks, matchmaking and delivery when HTTP
	// requests saturate the interactive pool.
	workerConf := conf.Copy()
	workerConf.MaxConns = 12
	workers, err := pgxpool.NewWithConfig(parent, workerConf)
	if err != nil {
		return err
	}
	defer workers.Close()
	svc := arena.New(pool)
	rt := realtime.New(apiURL, key, secret)
	users := auth.New(pool, mailer)
	if enabled := os.Getenv("REVIEW_LOGIN_ENABLED"); enabled != "" && enabled != "true" {
		if err := users.DisableReview(parent); err != nil {
			return err
		}
	} else {
		slog.Warn("shared review login enabled")
	}
	mux := http.NewServeMux()
	mux.Handle("/admin/", admin.Handler(pool, os.Getenv("ADMIN_KEY")))
	mux.Handle("/", api.Handler(pool, users, svc, rt))
	handler, err := api.TrustedProxy(mux, os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 4 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16384,
	}

	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	if path := os.Getenv("FCM_CREDENTIALS_FILE"); path != "" {
		send, err := push.Firebase(ctx, path)
		if err != nil {
			return err
		}
		stopped := make(chan struct{})
		go func() { defer close(stopped); push.Run(ctx, workers, send) }()
		defer func() { cancel(); <-stopped }()
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		arena.New(workers).Run(ctx, rt)
	}()
	defer func() {
		cancel()
		<-done
	}()

	serve := make(chan error, 1)
	go func() { serve <- srv.ListenAndServe() }()
	slog.Info("SHASTI listening", "address", addr)
	select {
	case err := <-serve:
		return err
	case <-ctx.Done():
		shutdown, stop := context.WithTimeout(context.Background(), 15*time.Second)
		defer stop()
		return srv.Shutdown(shutdown)
	}
}
