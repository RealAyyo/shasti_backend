// Package api exposes the mobile HTTP command and snapshot endpoints.
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/limit"
	"github.com/RealAyyo/shasti_backend/internal/realtime"
	"github.com/jackc/pgx/v5/pgxpool"
)

type endpoint func(*http.Request, string) (any, error)

func Handler(pool *pgxpool.Pool, users *auth.Service, svc *arena.Service, rt *realtime.Client) http.Handler {
	mux := http.NewServeMux()
	users.RegisterRoutes(mux)
	mux.HandleFunc("GET /v1/version", version)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if pool.Ping(ctx) != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	route := func(path string, fn endpoint) {
		mux.HandleFunc(path, func(w http.ResponseWriter, r *http.Request) {
			id, err := users.Authenticate(r)
			var result any
			if err == nil {
				result, err = fn(r, id)
			}
			respond(w, result, err)
		})
	}
	socialRoutes(route, svc, rt)
	var joins, social limit.Window
	route("POST /v1/actions", func(r *http.Request, id string) (any, error) {
		var c arena.Command
		if !decode(r, &c) {
			return nil, arena.ErrInvalid
		}
		if c.Social() && !social.Allow(id, 30) {
			return nil, arena.ErrLimited
		}
		if c.Type == "join_room" && !joins.Allow(id, 10) {
			return nil, arena.ErrLimited
		}
		return svc.Do(r.Context(), id, c)
	})
	route("POST /v1/presence", func(r *http.Request, id string) (any, error) {
		var p struct {
			Online *bool `json:"online"`
		}
		if !decode(r, &p) || p.Online == nil {
			return nil, arena.ErrInvalid
		}
		return nil, svc.Presence(r.Context(), id, *p.Online)
	})
	route("GET /v1/current", func(r *http.Request, id string) (any, error) { return svc.Current(r.Context(), id) })
	route("GET /v1/games/{game}", func(r *http.Request, id string) (any, error) { return svc.Game(r.Context(), id, r.PathValue("game")) })
	route("GET /v1/games/{game}/replay", func(r *http.Request, id string) (any, error) { return svc.Replay(r.Context(), id, r.PathValue("game")) })
	route("GET /v1/games", func(r *http.Request, id string) (any, error) {
		q := r.URL.Query()
		limit := 20
		if q.Has("limit") {
			limit, _ = strconv.Atoi(q.Get("limit"))
		}
		return svc.History(r.Context(), id, q.Get("cursor"), limit)
	})
	route("POST /v1/realtime/token", func(r *http.Request, id string) (any, error) {
		now := time.Now().UTC()
		token, err := rt.Token(id, now)
		return map[string]any{"token": token, "expires_at": now.Add(realtime.TokenTTL)}, err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		r.Body = http.MaxBytesReader(w, r.Body, 8192)
		ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
		defer cancel()
		mux.ServeHTTP(w, r.WithContext(ctx))
	})
}

func decode(r *http.Request, dst any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(dst) == nil && d.Decode(new(any)) == io.EOF
}

func respond(w http.ResponseWriter, data any, err error) {
	status := http.StatusOK
	if err != nil {
		switch {
		case errors.Is(err, auth.ErrUnauthorized):
			status = http.StatusUnauthorized
			err = errors.New("unauthorized")
		case errors.Is(err, arena.ErrGuest), errors.Is(err, auth.ErrNameRequired):
			status = http.StatusForbidden
		case errors.Is(err, arena.ErrMissing):
			status = http.StatusNotFound
		case errors.Is(err, arena.ErrInvalid):
			status = http.StatusBadRequest
		case errors.Is(err, arena.ErrBusy), errors.Is(err, arena.ErrConflict):
			status = http.StatusConflict
		case errors.Is(err, arena.ErrLimited):
			status = http.StatusTooManyRequests
		default:
			slog.Error("request failed", "error", err)
			status = http.StatusInternalServerError
			err = errors.New("internal")
		}
		data = map[string]string{"error": err.Error()}
	}
	if data == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}
