package auth_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestSessionBoundaries(t *testing.T) {
	t.Run("Чужая учётная запись, бот и занятое имя защищены от перезаписи", func(t *testing.T) {
		pool := testdb.New(t)
		box := new(messageBox)
		c := newClient(auth.New(pool, box), box)
		var guest, owner session
		expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, &guest)
		expect(t, c.request("PATCH", "/v1/me", guest.Token, `{"name":"GuestName"}`), 403, nil)

		body := c.verification(t, "owner@example.test")
		withName := strings.TrimSuffix(body, "}") + `,"name":"FirstPlayer"}`
		expect(t, c.request("POST", "/v1/auth/verify", "", withName), 200, &owner)
		if owner.Player.Guest || owner.Player.Name != "FirstPlayer" || owner.Player.ID == guest.Player.ID {
			t.Fatal("unexpected account")
		}

		otherCode := c.verification(t, "another@example.test")
		expect(t, c.request("POST", "/v1/auth/verify", owner.Token, otherCode), 401, nil)
		expect(t, c.request("GET", "/v1/me", owner.Token, ""), 200, nil)
		conflict := strings.TrimSuffix(otherCode, "}") + `,"name":"firstplayer"}`
		expect(t, c.request("POST", "/v1/auth/verify", guest.Token, conflict), 409, nil)
		var after player
		expect(t, c.request("GET", "/v1/me", guest.Token, ""), 200, &after)
		if after != guest.Player {
			t.Fatal("guest was modified on name conflict")
		}
		expect(t, c.request("POST", "/v1/auth/verify", guest.Token, otherCode), 200, nil)

		var bot string
		if err := pool.QueryRow(t.Context(), "INSERT INTO players(name,is_bot) VALUES('LocalBot',true) RETURNING id").Scan(&bot); err != nil {
			t.Fatal(err)
		}
		var public map[string]any
		expect(t, c.request("GET", "/v1/players/"+bot, owner.Token, ""), 200, &public)
		if len(public) != 5 || public["id"] != bot || public["name"] != "LocalBot" {
			t.Fatal("invalid public bot profile")
		}
		expect(t, c.request("PATCH", "/v1/me", owner.Token, `{"name":"localbot"}`), 409, nil)
		expect(t, c.request("GET", "/v1/players/not-a-uuid", owner.Token, ""), 400, nil)
	})
}

func TestRequestBoundaries(t *testing.T) {
	t.Run("Некорректный запрос не отправляет письмо, частота запросов ограничена", func(t *testing.T) {
		box := new(messageBox)
		c := newClient(auth.New(nil, box), box)
		for i := range 10 {
			body := fmt.Sprintf(`{"email":"bad\r\nTo: victim%d@example.test"}`, i)
			expect(t, c.request("POST", "/v1/auth/request-code", "", body), 400, nil)
		}
		expect(t, c.request("POST", "/v1/auth/request-code", "", `{"email":"next@example.test"}`), 429, nil)
		if box.code != "" {
			t.Fatal("unexpected delivery")
		}
	})
}
