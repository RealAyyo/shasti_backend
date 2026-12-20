package api

import (
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/limit"
	"github.com/RealAyyo/shasti_backend/internal/realtime"
)

func version(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	platform := q.Get("platform")
	build, err := strconv.ParseUint(q.Get("build"), 10, 53)
	if err != nil || build == 0 || len(q["platform"]) != 1 || len(q["build"]) != 1 || (platform != "ios" && platform != "android") {
		respond(w, nil, arena.ErrInvalid)
		return
	}
	key := "MIN_BUILD_IOS"
	if platform == "android" {
		key = "MIN_BUILD_ANDROID"
	}
	raw := os.Getenv(key)
	if raw == "" {
		raw = "1"
	}
	minimum, err := strconv.ParseUint(raw, 10, 53)
	if err != nil || minimum == 0 {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	respond(w, map[string]any{"platform": platform, "min_build": minimum, "update_required": build < minimum, "turn_clocks": true, "formations": true}, nil)
}

func socialRoutes(route func(string, endpoint), svc *arena.Service, rt *realtime.Client) {
	var search, watch, reads limit.Window
	route("GET /v1/players", func(r *http.Request, a string) (any, error) {
		if !search.Allow(a, 30) {
			return nil, arena.ErrLimited
		}
		return svc.Search(r.Context(), a, r.URL.Query().Get("q"))
	})
	route("GET /v1/social", func(r *http.Request, a string) (any, error) {
		if !reads.Allow(a, 60) {
			return nil, arena.ErrLimited
		}
		return svc.Social(r.Context(), a)
	})
	route("GET /v1/privacy", func(r *http.Request, a string) (any, error) { return svc.Privacy(r.Context(), a) })
	route("PUT /v1/privacy", func(r *http.Request, a string) (any, error) {
		var p arena.Privacy
		if !decode(r, &p) {
			return nil, arena.ErrInvalid
		}
		return nil, svc.SetPrivacy(r.Context(), a, p)
	})
	route("GET /v1/players/{id}/games", func(r *http.Request, a string) (any, error) {
		q := r.URL.Query()
		n := 20
		if q.Has("limit") {
			n, _ = strconv.Atoi(q.Get("limit"))
		}
		return svc.ProfileHistory(r.Context(), a, r.PathValue("id"), q.Get("cursor"), n)
	})
	route("GET /v1/players/{id}/games/{game}/replay", func(r *http.Request, a string) (any, error) {
		return svc.ProfileReplay(r.Context(), a, r.PathValue("id"), r.PathValue("game"))
	})
	route("GET /v1/players/{id}/head-to-head", func(r *http.Request, a string) (any, error) {
		return svc.Stats(r.Context(), a, r.PathValue("id"))
	})
	route("POST /v1/players/{id}/watch", func(r *http.Request, a string) (any, error) {
		if !watch.Allow(a, 120) {
			return nil, arena.ErrLimited
		}
		snapshot, err := svc.Watch(r.Context(), a, r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		token, err := rt.WatchToken(a, snapshot.Game.ID, now)
		return map[string]any{"game": snapshot.Game, "viewers": snapshot.Viewers, "channel": "watch:" + snapshot.Game.ID, "token": token, "expires_at": now.Truncate(time.Second).Add(time.Minute)}, err
	})
	route("DELETE /v1/watch", func(r *http.Request, a string) (any, error) { return nil, svc.StopWatching(r.Context(), a) })
	route("GET /v1/games/{game}/viewers", func(r *http.Request, a string) (any, error) {
		n, err := svc.Viewers(r.Context(), a, r.PathValue("game"))
		return map[string]int{"viewers": n}, err
	})
}
