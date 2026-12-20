package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/arena"
	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestПолитикаПубличнаВОбеихВерсиях(t *testing.T) {
	t.Setenv("PRIVACY_OPERATOR", "SHASTI <test>")
	h := Handler(nil, auth.New(nil, nil), arena.New(nil), nil)
	for _, v := range []struct{ lang, other, title string }{{"ru", "en", "Политика конфиденциальности"}, {"en", "ru", "Privacy Policy"}} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/v1/privacy-policy/"+v.lang, nil))
		if w.Code != 200 || w.Header().Get("Content-Language") != v.lang || w.Header().Get("Content-Type") != "text/html; charset=utf-8" {
			t.Fatalf("%s: %d %v", v.lang, w.Code, w.Header())
		}
		for _, want := range []string{v.title, "SHASTI &lt;test&gt;", "i@shasti.ru", `lang="` + v.lang + `"`, `href="/v1/privacy-policy/` + v.other + `"`} {
			if !strings.Contains(w.Body.String(), want) {
				t.Errorf("%s missing %s", v.lang, want)
			}
		}
	}
	for path, want := range map[string]int{"/v1/privacy": 401, "/v1/privacy-policy/fr": 404} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
}

func accountClient(t *testing.T, h http.Handler) func(string, string, string, string, int) string {
	t.Helper()
	return func(method, path, token, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s got %d want %d", method, path, w.Code, want)
		}
		return w.Body.String()
	}
}

func TestУдалениеТолькоСвоегоАккаунтаИПриватностьЖалобы(t *testing.T) {
	p := testdb.New(t)
	req := accountClient(t, Handler(p, auth.New(p, nil), arena.New(p), nil))
	guest := func() (string, string) {
		var response struct {
			Token  string
			Player struct{ ID string }
		}
		if err := json.Unmarshal([]byte(req("POST", "/v1/auth/guest", "", "{}", 200)), &response); err != nil {
			t.Fatal(err)
		}
		return response.Token, response.Player.ID
	}
	a, id := guest()
	b, other := guest()
	const confirm = `{"confirm":true}`
	const report = `{"reason":"spam","comment":"private message"}`
	path := "/v1/players/" + other + "/reports"
	req("POST", path, "", report, 401)
	req("POST", path, b, report, 400)
	req("POST", path, a, `{"reason":"invalid"}`, 400)
	req("POST", path, a, report, 204)
	req("GET", path, b, "", 405)
	if strings.Contains(req("GET", "/v1/me", b, "", 200), "private message") {
		t.Fatal("report leaked")
	}
	req("DELETE", "/v1/me", "", confirm, 401)
	for _, body := range []string{"", "{}", `{"confirm":false}`, fmt.Sprintf(`{"confirm":true,"id":%q}`, other)} {
		req("DELETE", "/v1/me", a, body, 400)
	}
	req("GET", "/v1/me", a, "", 200)
	req("DELETE", "/v1/me", a, confirm, 204)
	req("DELETE", "/v1/me", a, confirm, 401)
	req("GET", "/v1/me", a, "", 401)
	req("GET", "/v1/me", b, "", 200)
	req("GET", "/v1/players/"+id, b, "", 404)
	if _, err := p.Exec(t.Context(), "update players set email='incomplete@example.org',needs_name=true where id=$1", other); err != nil {
		t.Fatal(err)
	}
	req("DELETE", "/v1/me", b, confirm, 204)
}

type accountMailbox struct{ code string }

func (m *accountMailbox) SendCode(_ context.Context, _, code string) error {
	m.code = code
	return nil
}

func TestУдалениеОтзываетКодИПовторныйВходСоздаётНовыйПрофиль(t *testing.T) {
	p := testdb.New(t)
	mailbox := new(accountMailbox)
	req := accountClient(t, Handler(p, auth.New(p, mailbox), arena.New(p), nil))
	requestCode := func() string {
		var reply struct{ Challenge string }
		body := req("POST", "/v1/auth/request-code", "", `{"email":"reuse@example.org"}`, 200)
		if err := json.Unmarshal([]byte(body), &reply); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`{"challenge":%q,"code":%q,"name":"Again_7"}`, reply.Challenge, mailbox.code)
	}
	login := func() (string, string) {
		var issued struct {
			Token  string
			Player struct{ ID string }
		}
		body := req("POST", "/v1/auth/verify", "", requestCode(), 200)
		if err := json.Unmarshal([]byte(body), &issued); err != nil {
			t.Fatal(err)
		}
		return issued.Token, issued.Player.ID
	}
	token, id := login()
	if _, err := p.Exec(t.Context(), "update email_codes set sent_at=now()-interval '2 minutes'"); err != nil {
		t.Fatal(err)
	}
	stale := requestCode()
	req("DELETE", "/v1/me", token, `{"confirm":true}`, 204)
	req("POST", "/v1/auth/verify", "", stale, 401)
	newToken, newID := login()
	if newID == "" || newID == id || newToken == token {
		t.Fatal("deleted profile reused")
	}
	req("GET", "/v1/me", token, "", 401)
	req("GET", "/v1/me", newToken, "", 200)
}
