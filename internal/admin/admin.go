// Package admin serves a read-only analytics dashboard, separate from player login.
package admin

import (
	"context"
	"crypto/subtle"
	"embed"
	"errors"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/limit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed web/* sql/*
var files embed.FS

var uuid = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")

func Handler(pool *pgxpool.Pool, key string) http.Handler {
	if len(key) < 32 {
		return http.NotFoundHandler()
	}
	web, _ := fs.Sub(files, "web")
	mux := http.NewServeMux()
	mux.Handle("GET /admin/", http.StripPrefix("/admin/", http.FileServerFS(web)))
	var attempts limit.Window
	slots := make(chan struct{}, 2)
	for _, view := range []string{"overview", "summary", "live", "retention", "players", "player", "games", "steps", "balance", "records", "reports", "queue"} {
		query := viewSQL(view)
		mux.HandleFunc("GET /admin/api/"+view, func(w http.ResponseWriter, r *http.Request) {
			if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+key)) != 1 {
				ip, _, _ := net.SplitHostPort(r.RemoteAddr)
				if !attempts.Allow(ip, 10) {
					w.WriteHeader(429)
					return
				}
				w.WriteHeader(401)
				return
			}
			args, ok := parameters(r, view)
			if !ok {
				w.WriteHeader(400)
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
			defer cancel()
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			case <-ctx.Done():
				w.WriteHeader(503)
				return
			}
			// One SELECT per view. READ COMMITTED gives all its aggregates the same snapshot.
			var data []byte
			err := pool.QueryRow(ctx, query, args).Scan(&data)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && data == nil {
				w.WriteHeader(404)
				return
			}
			if err != nil {
				if r.Context().Err() == nil {
					slog.Error("admin read", "view", view, "error", err)
				}
				w.WriteHeader(503)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Write(data)
		})
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		mux.ServeHTTP(w, r)
	})
}

func viewSQL(view string) string {
	if view == "overview" {
		return "select json_build_array((" + viewSQL("summary") + "),(" + viewSQL("live") + "))"
	}
	return sqlFile("common") + sqlFile(view)
}

func sqlFile(name string) string {
	data, err := files.ReadFile("sql/" + name + ".sql")
	if err != nil {
		panic(err)
	}
	return string(data)
}

func parameters(r *http.Request, view string) (pgx.NamedArgs, bool) {
	q := r.URL.Query()
	days := 7
	if q.Has("days") {
		var err error
		days, err = strconv.Atoi(q.Get("days"))
		if err != nil || days != 0 && days != 1 && days != 7 && days != 30 && days != 90 {
			return nil, false
		}
	}
	id := q.Get("id")
	if (id != "" || view == "player" || view == "steps") && !uuid.MatchString(id) {
		return nil, false
	}
	page := 0
	if q.Has("page") {
		var err error
		page, err = strconv.Atoi(q.Get("page"))
		if err != nil || page < 0 || page > 1000000 {
			return nil, false
		}
	}
	if len(q.Get("q")) > 128 {
		return nil, false
	}
	return pgx.NamedArgs{"days": days, "id": id, "offset": page * 25, "q": strings.TrimSpace(q.Get("q")), "filter": q.Get("filter"), "sort": q.Get("sort")}, true
}
