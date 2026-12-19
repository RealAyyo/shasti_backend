package auth_test

import (
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestНикОбязателенДоОткрытияПрофилей(t *testing.T) {
	pool := testdb.New(t)
	box := new(messageBox)
	c := newClient(auth.New(pool, box), box)
	var issued struct {
		Token  string
		Player struct {
			ID        string
			NeedsName bool `json:"needs_name"`
		}
	}
	body := c.verification(t, "new@example.test")
	expect(t, c.request("POST", "/v1/auth/verify", "", body), 200, &issued)
	if !issued.Player.NeedsName {
		t.Fatal("нет запроса ника")
	}
	path := "/v1/players/" + issued.Player.ID
	expect(t, c.request("GET", path, issued.Token, ""), 403, nil)
	expect(t, c.request("GET", "/v1/me", issued.Token, ""), 200, nil)
	var p struct {
		NeedsName bool `json:"needs_name"`
	}
	p.NeedsName = true
	expect(t, c.request("PATCH", "/v1/me", issued.Token, `{"name":"Игрок_201"}`), 200, &p)
	if p.NeedsName {
		t.Fatal("ник не сохранён")
	}
	expect(t, c.request("GET", path, issued.Token, ""), 200, nil)
}
