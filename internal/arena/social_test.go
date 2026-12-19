package arena

import (
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/db"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func rejectSocial(t *testing.T, s *Service, a, kind, b, invite string) {
	t.Helper()
	if _, err := s.Do(ctx, a, Command{ID: key(), Type: kind, PlayerID: b, InviteID: invite}); err == nil {
		t.Fatal(kind)
	}
}
func friends(t *testing.T, s *Service, a, b string) {
	t.Helper()
	must(t, s, a, Command{Type: "friend_request", PlayerID: b})
	must(t, s, b, Command{Type: "friend_accept", PlayerID: a})
}

func TestДружбаБлокировкиИПриглашения(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c := player(t, s, false), player(t, s, false), player(t, s, true)
	check(t, db.Migrate(ctx, s.pool))
	rejectSocial(t, s, c, "friend_request", a, "")
	rejectSocial(t, s, a, "friend_request", a, "")
	rejectSocial(t, s, a, "friend_request", c, "")
	list, err := s.Search(ctx, a, "player")
	check(t, err)
	data, _ := json.Marshal(list)
	if len(list) != 1 || list[0].ID != b || strings.Contains(string(data), "email") {
		t.Fatal(string(data))
	}
	must(t, s, a, Command{Type: "friend_request", PlayerID: b})
	rejectSocial(t, s, a, "friend_accept", b, "")
	rejectSocial(t, s, b, "friend_request", a, "")
	must(t, s, b, Command{Type: "friend_decline", PlayerID: a})
	friends(t, s, a, b)
	check(t, s.Presence(ctx, b, true))
	items, err := s.Social(ctx, a)
	check(t, err)
	if len(items) != 1 || items[0].Relation != "friend" || items[0].Status != "online" {
		t.Fatal(items)
	}
	invite := must(t, s, a, Command{Type: "invite", PlayerID: b}).InviteID
	rejectSocial(t, s, a, "accept_invite", b, invite)
	must(t, s, b, Command{Type: "block", PlayerID: a})
	rejectSocial(t, s, b, "accept_invite", a, invite)
	rejectSocial(t, s, a, "friend_request", b, "")
	items, err = s.Social(ctx, a)
	check(t, err)
	if len(items) != 0 {
		t.Fatal(items)
	}
	must(t, s, b, Command{Type: "unblock", PlayerID: a})
	friends(t, s, a, b)
	rejectSocial(t, s, b, "accept_invite", a, invite)
	invite = must(t, s, b, Command{Type: "invite", PlayerID: a}).InviteID
	_, err = s.pool.Exec(ctx, "update invitations set expires_at=now()")
	check(t, err)
	rejectSocial(t, s, a, "accept_invite", b, invite)
	invite = must(t, s, a, Command{Type: "invite", PlayerID: b}).InviteID
	must(t, s, b, Command{Type: "queue"})
	rejectSocial(t, s, b, "accept_invite", a, invite)
	current, err := s.Current(ctx, a)
	check(t, err)
	if current.Status != "idle" {
		t.Fatal(current)
	}
	must(t, s, b, Command{Type: "cancel_queue"})
	var wg sync.WaitGroup
	var successes atomic.Int32
	for range 4 {
		wg.Go(func() {
			if _, err := s.Do(ctx, b, Command{ID: key(), Type: "accept_invite", PlayerID: a, InviteID: invite}); err == nil {
				successes.Add(1)
			}
		})
	}
	wg.Wait()
	current, err = s.Current(ctx, a)
	check(t, err)
	if successes.Load() != 1 || current.Status != "waiting" || current.Game.Black.ID != b {
		t.Fatal(current)
	}
	var events int
	check(t, s.pool.QueryRow(ctx, "select count(*) from outbox where payload->>'type'='social'").Scan(&events))
	if events == 0 {
		t.Fatal("нет уведомлений")
	}
}

func TestПросмотрИПриватность(t *testing.T) {
	s := New(testdb.New(t))
	a, b, v := player(t, s, false), player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	deny := func() {
		t.Helper()
		if _, err := s.Watch(ctx, v, a); err == nil {
			t.Fatal("просмотр разрешён")
		}
	}
	deny()
	friends(t, s, v, a)
	for range 2 {
		w, err := s.Watch(ctx, v, a)
		check(t, err)
		if w.Game.ID != g.ID || w.Game.Code != "" || w.Game.State == nil || w.Viewers != 1 {
			t.Fatal(w)
		}
	}
	if _, err := s.Do(ctx, v, Command{ID: key(), Type: "resign", GameID: g.ID, Version: g.Version}); err == nil {
		t.Fatal("ход зрителя")
	}
	check(t, s.SetPrivacy(ctx, b, Privacy{"nobody", "friends"}))
	deny()
	check(t, s.SetPrivacy(ctx, b, Privacy{"friends", "friends"}))
	must(t, s, b, Command{Type: "block", PlayerID: v})
	deny()
	must(t, s, b, Command{Type: "unblock", PlayerID: v})
	_, err := s.Watch(ctx, v, a)
	check(t, err)
	must(t, s, b, Command{Type: "resign", Version: g.Version, GameID: g.ID})
	deny()
	page, err := s.ProfileHistory(ctx, v, a, "", 10)
	check(t, err)
	if len(page.Games) != 1 {
		t.Fatal(page)
	}
	steps, err := s.ProfileReplay(ctx, v, a, g.ID)
	check(t, err)
	if len(steps) != 2 || steps[1].State.Reason != "resign" {
		t.Fatal(steps)
	}
	check(t, s.SetPrivacy(ctx, b, Privacy{"all", "nobody"}))
	page, err = s.ProfileHistory(ctx, v, a, "", 10)
	check(t, err)
	if len(page.Games) != 0 {
		t.Fatal(page)
	}
	if _, err = s.ProfileReplay(ctx, v, a, g.ID); err == nil {
		t.Fatal("закрытый повтор")
	}
	_, err = s.Replay(ctx, a, g.ID)
	check(t, err)
	stats, err := s.Stats(ctx, a, b)
	check(t, err)
	if stats.Wins != 1 || stats.Losses != 0 {
		t.Fatal(stats)
	}
}
