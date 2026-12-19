package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

type messageBox struct {
	email string
	code  string
	fail  bool
}

func (m *messageBox) SendCode(_ context.Context, email, code string) error {
	if m.fail {
		return errors.New("SMTP unavailable")
	}
	m.email, m.code = email, code
	return nil
}

type player struct {
	ID     string
	Name   string
	Guest  bool
	Rating int
}

type session struct {
	Token     string
	Player    player
	ExpiresAt time.Time `json:"expires_at"`
}

type client struct {
	handler http.Handler
	box     *messageBox
}

func newClient(service *auth.Service, box *messageBox) client {
	mux := http.NewServeMux()
	service.RegisterRoutes(mux)
	return client{handler: mux, box: box}
}

func (c client) request(method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	c.handler.ServeHTTP(w, r)
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, dest any) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, status, w.Body.String())
	}
	if dest != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dest); err != nil {
			t.Fatal(err)
		}
	}
}

func (c client) verification(t *testing.T, email string) string {
	t.Helper()
	var response struct{ Challenge string }
	w := c.request("POST", "/v1/auth/request-code", "", fmt.Sprintf(`{"email":%q}`, email))
	expect(t, w, 200, &response)
	if len(response.Challenge) < 40 || len(c.box.code) != 6 || c.box.email != strings.ToLower(email) {
		t.Fatal("invalid challenge or recipient")
	}
	if strings.Contains(w.Body.String(), `"code":`) {
		t.Fatal("code leaked to API")
	}
	return fmt.Sprintf(`{"challenge":%q,"code":%q}`, response.Challenge, c.box.code)
}

func TestGuestUpgrade(t *testing.T) {
	t.Run("Гость сохраняет ID, прежний токен и использованный код теряют силу", func(t *testing.T) {
		pool := testdb.New(t)
		mailbox := new(messageBox)
		c := newClient(auth.New(pool, mailbox), mailbox)
		var guest, registered, login session
		expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, &guest)
		if guest.Token == "" || guest.Player.ID == "" || !guest.Player.Guest || guest.Player.Rating != 1000 {
			t.Fatal("unexpected guest")
		}

		body := c.verification(t, "Example@Example.test")
		expect(t, c.request("POST", "/v1/auth/verify", guest.Token, body), 200, &registered)
		if registered.Token == guest.Token || registered.Player.ID != guest.Player.ID || registered.Player.Guest || registered.ExpiresAt.Before(time.Now()) {
			t.Fatal("failed to upgrade the guest and rotate the session")
		}
		expect(t, c.request("GET", "/v1/me", guest.Token, ""), 401, nil)
		expect(t, c.request("POST", "/v1/auth/verify", "", body), 401, nil)
		expect(t, c.request("PATCH", "/v1/me", registered.Token, `{"name":"Алекс_42"}`), 200, nil)
		expect(t, c.request("PATCH", "/v1/me", registered.Token, `{"name":"abc","rating":9999}`), 400, nil)

		w := c.request("GET", "/v1/players/"+guest.Player.ID, registered.Token, "")
		var profile map[string]any
		expect(t, w, 200, &profile)
		if len(profile) != 5 || profile["id"] != guest.Player.ID || profile["name"] != "Алекс_42" || profile["rating"] != float64(1000) || profile["wins"] != float64(0) || profile["losses"] != float64(0) {
			t.Fatalf("unexpected public profile %v", profile)
		}
		expect(t, c.request("GET", "/v1/players/"+guest.Player.ID, "", ""), 401, nil)

		if _, err := pool.Exec(t.Context(), "UPDATE email_codes SET sent_at=sent_at-interval '2 minutes'"); err != nil {
			t.Fatal(err)
		}
		loginBody := c.verification(t, "example@example.test")
		expect(t, c.request("POST", "/v1/auth/verify", "", loginBody), 200, &login)
		if login.Player != (player{ID: guest.Player.ID, Name: "Алекс_42", Rating: 1000}) || login.Token == registered.Token {
			t.Fatal("login did not restore account")
		}
		expect(t, c.request("POST", "/v1/auth/logout", registered.Token, ""), 204, nil)
		expect(t, c.request("GET", "/v1/me", registered.Token, ""), 401, nil)
		expect(t, c.request("GET", "/v1/me", login.Token, ""), 200, nil)
	})
}

func TestSingleUse(t *testing.T) {
	t.Run("Из параллельных проверок одного кода проходит только одна", func(t *testing.T) {
		pool := testdb.New(t)
		box := new(messageBox)
		c := newClient(auth.New(pool, box), box)
		body := c.verification(t, "one@example.test")
		start := make(chan struct{})
		outcomes := make(chan int, 8)
		for range cap(outcomes) {
			go func() {
				<-start
				outcomes <- c.request("POST", "/v1/auth/verify", "", body).Code
			}()
		}
		close(start)
		success := 0
		for range cap(outcomes) {
			switch status := <-outcomes; status {
			case 200:
				success++
			case 401:
			default:
				t.Errorf("HTTP %d", status)
			}
		}
		var n int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM sessions").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if success != 1 || n != 1 {
			t.Fatalf("success=%d sessions=%d", success, n)
		}
	})
}

func TestFailedVerification(t *testing.T) {
	t.Run("Превышение попыток, истечение срока или сбой доставки исключают вход", func(t *testing.T) {
		pool := testdb.New(t)
		box := new(messageBox)
		c := newClient(auth.New(pool, box), box)
		box.fail = true
		expect(t, c.request("POST", "/v1/auth/request-code", "", `{"email":"fail@example.test"}`), 503, nil)
		box.fail = false
		body := c.verification(t, "fail@example.test")
		expect(t, c.request("POST", "/v1/auth/request-code", "", `{"email":"fail@example.test"}`), 429, nil)
		wrong := "000000"
		if box.code == wrong {
			wrong = "111111"
		}
		for range 5 {
			expect(t, c.request("POST", "/v1/auth/verify", "", strings.Replace(body, `"code":"`+box.code, `"code":"`+wrong, 1)), 401, nil)
		}
		expect(t, c.request("POST", "/v1/auth/verify", "", body), 401, nil)
		expired := c.verification(t, "expired@example.test")
		if _, err := pool.Exec(t.Context(), "UPDATE email_codes SET sent_at=sent_at-interval '1 day', expires_at=expires_at-interval '1 day'"); err != nil {
			t.Fatal(err)
		}
		expect(t, c.request("POST", "/v1/auth/verify", "", expired), 401, nil)
		var count int
		if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM players WHERE NOT is_bot").Scan(&count); err != nil || count != 0 {
			t.Fatalf("unexpected account count %d: %v", count, err)
		}
	})
}

func TestAtomicUpgrade(t *testing.T) {
	t.Run("Сбой записи сессии не меняет гостя и не расходует код", func(t *testing.T) {
		pool := testdb.New(t)
		box := new(messageBox)
		c := newClient(auth.New(pool, box), box)
		var guest session
		expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, &guest)
		body := c.verification(t, "atomic@example.test")
		if _, err := pool.Exec(t.Context(), "ALTER TABLE sessions ADD CONSTRAINT inject_failure CHECK (false) NOT VALID"); err != nil {
			t.Fatal(err)
		}
		expect(t, c.request("POST", "/v1/auth/verify", guest.Token, body), 500, nil)
		var who player
		expect(t, c.request("GET", "/v1/me", guest.Token, ""), 200, &who)
		if who != guest.Player {
			t.Fatal("partial upgrade")
		}
		if _, err := pool.Exec(t.Context(), "ALTER TABLE sessions DROP CONSTRAINT inject_failure"); err != nil {
			t.Fatal(err)
		}
		expect(t, c.request("POST", "/v1/auth/verify", guest.Token, body), 200, nil)
	})
}

func TestSessionModel(t *testing.T) {
	t.Run("Смена, отзыв и истечение сессий согласованы с моделью", func(t *testing.T) {
		pool := testdb.New(t)
		box := new(messageBox)
		c := newClient(auth.New(pool, box), box)
		const seed = 101
		rng := rand.New(rand.NewPCG(seed, 7))
		runs := 1000
		if n, err := strconv.Atoi(os.Getenv("FC_RUNS_PG")); err == nil && n > 0 {
			runs = n
		}
		var guests [6]session
		for i := range guests {
			expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, &guests[i])
		}
		active := map[string]bool{}
		for _, g := range guests {
			active[g.Token] = true
		}
		var count [4]int
		for step := range runs {
			g := &guests[rng.IntN(len(guests))]
			kind := rng.IntN(len(count))
			count[kind]++
			switch kind {
			case 0:
				if !active[g.Token] {
					c = newClient(auth.New(pool, box), box)
					expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, g)
					active[g.Token] = true
				}
			case 1:
				if active[g.Token] {
					expect(t, c.request("POST", "/v1/auth/logout", g.Token, ""), 204, nil)
					active[g.Token] = false
				}
			case 2:
				hash := sha256.Sum256([]byte(g.Token))
				if _, err := pool.Exec(t.Context(), "UPDATE sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1", hash[:]); err != nil {
					t.Fatal(err)
				}
				active[g.Token] = false
			case 3:
				expect(t, c.request("GET", "/v1/me", strings.Repeat("x", 43), ""), 401, nil)
			}
			var p player
			resp := c.request("GET", "/v1/me", g.Token, "")
			if !active[g.Token] && resp.Code == 401 {
				continue
			}
			if !active[g.Token] || resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &p) != nil || p != g.Player {
				t.Fatalf("seed=%d step=%d op=%d active=%t status=%d", seed, step, kind, active[g.Token], resp.Code)
			}
		}
		t.Logf("seed=%d runs=%d renew/logout/expire/invalid=%v", seed, runs, count)
	})
}
