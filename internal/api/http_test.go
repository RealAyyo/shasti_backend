package api

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/realtime"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestМобильнаяСессияНеМожетПодменитьСерверныеДанные(t *testing.T) {
	pool := testdb.New(t)
	rt := realtime.New("http://127.0.0.1/api", "test", strings.Repeat("x", 32))
	handler := Handler(pool, auth.New(pool, nil), arena.New(pool), rt)
	var token string
	request := func(method, path, body string, status int) map[string]any {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d, want %d %s", method, path, w.Code, status, w.Body.String())
		}
		var data map[string]any
		if w.Body.Len() > 0 {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data
	}
	get := func(path string, status int) map[string]any { return request(http.MethodGet, path, "", status) }
	post := func(path, body string, status int) map[string]any {
		return request(http.MethodPost, path, body, status)
	}
	get("/health", 204)
	get("/v1/current", 401)
	token = post("/v1/auth/guest", "{}", 200)["token"].(string)
	post("/v1/realtime/token", "{}", 200)
	post("/v1/presence", "{}", 400)
	post("/v1/presence", `{"online":true}`, 204)
	for _, extra := range []string{`"turn_seconds":10`, `"blitz":true`, `"player_id":"someone"`, `"dice":[6,6]`, `"rating":2200`, `"deadline":"2030-01-01"`} {
		post("/v1/actions", fmt.Sprintf(`{"type":"queue","id":%q,%s}`, rand.Text(), extra), 400)
	}
	for _, value := range []string{"0", "null", "10.0", "9", "30", "-1", `"10"`, "true"} {
		post("/v1/actions", fmt.Sprintf(`{"type":"create_room","id":%q,"turn_seconds":%s}`, rand.Text(), value), 400)
	}
	post("/v1/actions", `{"type":"queue"}{}`, 400)
	post("/v1/actions", `{"type":"queue","id":"request-00000001","rated":true}`, 403)
	post("/v1/actions", `{"type":"queue","id":"request-00000002"}`, 200)
	if get("/v1/current", 200)["status"] != "queue" {
		t.Fatal("not queued")
	}
	post("/v1/actions", `{"type":"create_room","id":"request-00000003"}`, 409)
	post("/v1/actions", `{"type":"cancel_queue","id":"request-00000004"}`, 200)
	get("/v1/games", 200)
	get("/v1/games?limit=0", 400)
	get("/v1/games?cursor=abc", 400)
	get("/v1/games/bad-id", 404)
	get("/v1/games/bad-id/replay", 404)
	for i := range 11 {
		status := 404
		if i == 10 {
			status = 429
		}
		post("/v1/actions", fmt.Sprintf(`{"type":"join_room","id":%q,"code":"00000000"}`, rand.Text()), status)
	}
	post("/v1/auth/logout", "{}", 204)
	post("/v1/realtime/token", "{}", 401)
}
