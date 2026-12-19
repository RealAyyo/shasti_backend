package arena

import (
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/push"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestРеваншТолькоДрузьямИОтзывУведомления(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c := player(t, s, false), player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	must(t, s, a, Command{Type: "resign", GameID: g.ID, Version: g.Version})
	rematch := Command{ID: key(), Type: "rematch", GameID: g.ID, PlayerID: b}
	if _, err := s.Do(ctx, a, rematch); err == nil {
		t.Fatal("нет дружбы")
	}
	friends(t, s, a, c)
	if _, err := s.Do(ctx, a, Command{ID: key(), Type: "rematch", GameID: g.ID, PlayerID: c}); err == nil {
		t.Fatal("не тот соперник")
	}
	friends(t, s, a, b)
	_, err := s.pool.Exec(ctx, `with issued as (insert into sessions values(decode(repeat('fa',32),'hex'),$1,now()+interval '1 day') returning token_hash)
 insert into push_devices(session_hash,token) select token_hash,repeat('a',64) from issued`, b)
	check(t, err)
	check(t, s.Presence(ctx, b, true))
	invite := must(t, s, a, rematch)
	if invite.InviteID == "" || must(t, s, a, rematch) != invite {
		t.Fatal(invite)
	}
	rejectSocial(t, s, b, "invite", a, "")
	count := 0
	sender := func(msg push.Message) error {
		count++
		if msg.InviteID != invite.InviteID || msg.Token == "" || time.Until(msg.Expires) > time.Minute {
			t.Fatal("неверное приглашение")
		}
		return push.ErrRetry
	}
	check(t, push.Deliver(ctx, s.pool, sender))
	if count != 0 {
		t.Fatal("игрок в сети")
	}
	check(t, s.Presence(ctx, b, false))
	check(t, push.Deliver(ctx, s.pool, sender))
	if count != 1 {
		t.Fatal(count)
	}
	_, err = s.pool.Exec(ctx, "update push_jobs set available_at=now()")
	check(t, err)
	check(t, push.Deliver(ctx, s.pool, sender))
	if count != 2 {
		t.Fatal("нет повтора")
	}
	must(t, s, a, Command{Type: "cancel_invite", InviteID: invite.InviteID, PlayerID: b})
	check(t, push.Deliver(ctx, s.pool, sender))
	var n int
	check(t, s.pool.QueryRow(ctx, "select count(*) from push_jobs").Scan(&n))
	if count != 2 || n != 0 {
		t.Fatal(count, n)
	}
}
