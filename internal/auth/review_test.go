package auth_test

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

const reviewRequest = `{"email":" Test@Test999.ru "}`
const requestPath = "/v1/auth/request-code"
const verifyPath = "/v1/auth/verify"

func reviewLogin(t *testing.T, c client) string {
	t.Helper()
	var ticket struct {
		Challenge string
		Digits    int `json:"code_length"`
	}
	expect(t, c.request("POST", requestPath, "", reviewRequest), 200, &ticket)
	if ticket.Digits != 0 {
		t.Fatal(ticket.Digits)
	}
	return fmt.Sprintf(`{"challenge":%q,"code":"000000"}`, ticket.Challenge)
}

func TestПроверочныйВходНеПрисваиваетЧужойПрофиль(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	var real string
	if err := pool.QueryRow(ctx, "insert into players(name,email) values ('Existing','test@test999.ru') returning id").Scan(&real); err != nil {
		t.Fatal(err)
	}
	c := newClient(auth.New(pool, nil), nil)
	var guest, review session
	expect(t, c.request("POST", "/v1/auth/guest", "", ""), 200, &guest)
	body := reviewLogin(t, c)
	expect(t, c.request("POST", requestPath, "", reviewRequest), 429, nil)
	expect(t, c.request("POST", verifyPath, "", strings.Replace(body, `"000000"`, `"111111"`, 1)), 401, nil)
	if _, err := pool.Exec(ctx, "create trigger fail_issue before insert on sessions for each row execute function protect_replay()"); err != nil {
		t.Fatal(err)
	}
	expect(t, c.request("POST", verifyPath, "", body), 500, nil)
	if _, err := pool.Exec(ctx, "drop trigger fail_issue on sessions"); err != nil {
		t.Fatal(err)
	}
	replies := make(chan *httptest.ResponseRecorder, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			replies <- c.request("POST", verifyPath, guest.Token, body)
		}()
	}
	close(start)
	a, b := <-replies, <-replies
	if a.Code != 200 {
		a, b = b, a
	}
	expect(t, a, 200, &review)
	expect(t, b, 401, nil)
	if review.Player.Guest || review.Player.ID == "" || review.Player.ID == guest.Player.ID || review.Player.ID == real {
		t.Fatal("неверный профиль")
	}
	expect(t, c.request("GET", "/v1/me", guest.Token, ""), 200, nil)
	if _, err := pool.Exec(ctx, "delete from email_codes"); err != nil {
		t.Fatal(err)
	}
	pending := reviewLogin(t, c)
	off := auth.New(pool, nil)
	if err := off.DisableReview(ctx); err != nil {
		t.Fatal(err)
	}
	disabled := newClient(off, nil)
	expect(t, disabled.request("POST", requestPath, "", reviewRequest), 401, nil)
	expect(t, disabled.request("POST", verifyPath, "", pending), 401, nil)
	expect(t, disabled.request("GET", "/v1/me", review.Token, ""), 401, nil)
	expect(t, disabled.request("GET", "/v1/me", guest.Token, ""), 200, nil)
	var again session
	expect(t, c.request("POST", verifyPath, "", reviewLogin(t, c)), 200, &again)
	if again.Player.ID != review.Player.ID {
		t.Fatal("сменился профиль")
	}
}

func TestПроверочныйКодТолькоДляОдногоАдреса(t *testing.T) {
	pool := testdb.New(t)
	box := new(messageBox)
	c := newClient(auth.New(pool, box), box)
	body := reviewLogin(t, c)
	if box.email != "" {
		t.Fatal("SMTP")
	}
	expect(t, c.request("POST", verifyPath, "", strings.Replace(body, `"000000"`, `"0000"`, 1)), 400, nil)
	for range 5 {
		expect(t, c.request("POST", verifyPath, "", strings.Replace(body, `"000000"`, `"123456"`, 1)), 401, nil)
	}
	expect(t, c.request("POST", verifyPath, "", body), 401, nil)
	normal := c.verification(t, "test+extra@test999.ru")
	if box.code != "000000" {
		expect(t, c.request("POST", verifyPath, "", strings.Replace(normal, `"`+box.code+`"`, `"000000"`, 1)), 401, nil)
	}
	expect(t, c.request("POST", verifyPath, "", normal), 200, nil)
}
