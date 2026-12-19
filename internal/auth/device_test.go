package auth_test

import (
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestВыходУдаляетПривязкуУстройства(t *testing.T) {
	pool := testdb.New(t)
	box := new(messageBox)
	c := newClient(auth.New(pool, box), box)
	var issued session
	body := strings.TrimSuffix(c.verification(t, "push@example.test"), "}") + `,"name":"PushPlayer"}`
	expect(t, c.request("POST", "/v1/auth/verify", "", body), 200, &issued)
	for range 2 {
		expect(t, c.request("PUT", "/v1/me/device", issued.Token, `{"token":"`+strings.Repeat("x", 100)+`"}`), 204, nil)
	}
	for _, want := range []int{1, 0} {
		if want == 0 {
			expect(t, c.request("POST", "/v1/auth/logout", issued.Token, ""), 204, nil)
		}
		var count int
		if err := pool.QueryRow(t.Context(), "select count(*) from push_devices").Scan(&count); err != nil || count != want {
			t.Fatal(count, err)
		}
	}
}
