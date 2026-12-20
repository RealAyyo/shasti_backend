package arena

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/db"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func deletionSession(t *testing.T, s *Service, actor string) []byte {
	t.Helper()
	hash := make([]byte, 32)
	_, err := rand.Read(hash)
	check(t, err)
	_, err = s.pool.Exec(ctx, "insert into sessions values($1,$2,now()+interval '1 day')", hash, actor)
	check(t, err)
	return hash
}

func TestУдалениеПриЛюбомСостоянииИгрока(t *testing.T) {
	s := New(testdb.New(t))
	for i := range 24 {
		a, b := player(t, s, i%2 == 0), player(t, s, false)
		h := deletionSession(t, s, a)
		deletionSession(t, s, a)
		var id string
		switch (i / 2) % 6 {
		case 0:
		case 1:
			must(t, s, a, Command{Type: "queue"})
		case 2:
			id = must(t, s, a, Command{Type: "create_room"}).GameID
		case 3:
			r := must(t, s, b, Command{Type: "create_room"})
			id = r.GameID
			must(t, s, a, Command{Type: "join_room", Code: r.Code})
		case 4, 5:
			g := room(t, s, a, b)
			id = g.ID
			if (i/2)%6 == 5 {
				must(t, s, a, Command{Type: "resign", GameID: id, Version: g.Version})
			}
		}
		check(t, s.DeleteAccount(ctx, h))
		if !errors.Is(s.DeleteAccount(ctx, h), ErrMissing) {
			t.Fatal("old session still accepted")
		}
		var left bool
		check(t, s.pool.QueryRow(ctx, `select exists(select from players where id=$1) or
    exists(select from seats where player_id=$1) or exists(select from sessions where player_id=$1) or
    exists(select from games where $1 in(white_id,black_id)) or
    exists(select from receipts where player_id=$1) or exists(select from outbox where payload::text like '%'||$1::uuid::text||'%')`, a).Scan(&left))
		if left {
			t.Fatal("private data survived", i)
		}
		if (i/2)%6 >= 4 {
			g := view(t, s, b, id)
			if g.Status != "finished" || g.State.Reason != "resign" || g.winner() != b || !(g.White.Deleted || g.Black.Deleted) {
				t.Fatal(g)
			}
			steps, err := s.Replay(ctx, b, id)
			check(t, err)
			if len(steps) != 2 || steps[1].Kind != "resign" {
				t.Fatal(steps)
			}
			var wins int
			check(t, s.pool.QueryRow(ctx, "select wins from players where id=$1", b).Scan(&wins))
			if wins != i%2 {
				t.Fatal("wrong number of rated wins", wins)
			}
		} else if id != "" {
			var status string
			check(t, s.pool.QueryRow(ctx, "select status from games where id=$1", id).Scan(&status))
			if status != "canceled" {
				t.Fatal(status)
			}
		}
	}
	check(t, db.Migrate(ctx, s.pool))
}

func TestУдалениеАтомарноИНеВосстанавливаетПрофиль(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c := player(t, s, false), player(t, s, false), player(t, s, false)
	h := deletionSession(t, s, a)
	friends(t, s, a, b)
	must(t, s, c, Command{Type: "block", PlayerID: a})
	check(t, s.Presence(ctx, a, true))
	check(t, s.SetPrivacy(ctx, a, Privacy{"all", "all"}))
	_, err := s.pool.Exec(ctx, "insert into push_devices values($1,$2)", h, strings.Repeat("x", 32))
	check(t, err)
	must(t, s, b, Command{Type: "invite", PlayerID: a, Rated: false})
	var email, name string
	check(t, s.pool.QueryRow(ctx, "select email,name from players where id=$1", a).Scan(&email, &name))
	_, err = s.pool.Exec(ctx, `insert into email_codes(email,challenge_hash,code_hash,expires_at) values($1,$2,$2,now()+interval '1 minute')`, email, bytes.Repeat([]byte{1}, 32))
	check(t, err)
	check(t, s.Report(ctx, b, a, Report{Reason: "abuse"}))
	_, err = s.pool.Exec(ctx, `create function stop_delete() returns trigger language plpgsql as $$begin raise exception 'test failure';end$$;
 create trigger stop_delete before delete on players for each row execute function stop_delete()`)
	check(t, err)
	if s.DeleteAccount(ctx, h) == nil {
		t.Fatal("expected rollback")
	}
	for _, table := range []string{"sessions", "email_codes", "push_devices", "friendships", "blocks", "invitations", "privacy", "idle_presence", "player_reports"} {
		var n int
		check(t, s.pool.QueryRow(ctx, "select count(*) from "+table).Scan(&n))
		if n != 1 {
			t.Fatalf("%s partially deleted", table)
		}
	}
	_, err = s.pool.Exec(ctx, "drop trigger stop_delete on players")
	check(t, err)
	var wg sync.WaitGroup
	errs := make([]error, 8)
	for i := range errs {
		wg.Go(func() { errs[i] = s.DeleteAccount(ctx, h) })
	}
	wg.Wait()
	successes := 0
	for _, err := range errs {
		if err == nil {
			successes++
		} else if !errors.Is(err, ErrMissing) {
			t.Fatal(err)
		}
	}
	if successes != 1 {
		t.Fatal(successes)
	}
	for _, table := range []string{"sessions", "email_codes", "push_devices", "push_jobs", "friendships", "blocks", "invitations", "privacy", "idle_presence", "player_reports"} {
		var n int
		check(t, s.pool.QueryRow(ctx, "select count(*) from "+table).Scan(&n))
		if n != 0 {
			t.Fatalf("%s survived deletion", table)
		}
	}
	_, err = s.pool.Exec(ctx, "insert into players(email,name) values($1,$2)", email, name)
	check(t, err)
}

func TestЖалобыОграниченыИНеДублируются(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c := player(t, s, true), player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	if !errors.Is(s.Report(ctx, c, b, Report{GameID: g.ID, Reason: "cheating"}), ErrMissing) {
		t.Fatal("foreign game accepted")
	}
	for _, r := range []Report{{Reason: "abuse", Comment: strings.Repeat("я", 501)}, {Reason: "abuse", Comment: "a\x00b"}, {Reason: "other"}, {Reason: "unknown"}, {Reason: "spam", GameID: "oops"}} {
		if !errors.Is(s.Report(ctx, a, b, r), ErrInvalid) {
			t.Fatal("invalid report", r.Reason)
		}
	}
	report := Report{Reason: "cheating", GameID: g.ID, Comment: strings.Repeat("я", 500)}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := s.Report(ctx, a, b, report); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	var count int
	check(t, s.pool.QueryRow(ctx, "select count(*) from player_reports").Scan(&count))
	if count != 1 {
		t.Fatal(count)
	}
	for i := range 9 {
		check(t, s.Report(ctx, a, player(t, s, false), Report{Reason: "spam", Comment: fmt.Sprint(i)}))
	}
	check(t, s.Report(ctx, a, b, report))
	if !errors.Is(s.Report(ctx, a, c, Report{Reason: "spam"}), ErrLimited) {
		t.Fatal("budget exceeded")
	}
	_, err := s.pool.Exec(ctx, "update player_reports set created_at=now()-interval '91 days'")
	check(t, err)
	check(t, s.cleanup(ctx))
	check(t, s.pool.QueryRow(ctx, "select count(*) from player_reports").Scan(&count))
	if count != 0 {
		t.Fatal("retention", count)
	}
}
