package arena

import (
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestБлокировкаИсключаетПару(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	must(t, s, a, Command{Type: "block", PlayerID: b})
	for _, id := range []string{a, b} {
		must(t, s, id, Command{Type: "queue"})
	}
	check(t, s.Pair(ctx))
	for _, id := range []string{a, b} {
		must(t, s, id, Command{Type: "cancel_queue"})
	}
	r := must(t, s, b, Command{Type: "create_room"})
	if _, err := s.Do(ctx, a, Command{ID: key(), Type: "join_room", Code: r.Code}); err == nil {
		t.Fatal("блокировка не сработала")
	}
}

func TestКаналЗрителейНеРаскрываетДоску(t *testing.T) {
	s := New(testdb.New(t))
	a, b, v := player(t, s, false), player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	check(t, s.SetPrivacy(ctx, a, Privacy{"all", "friends"}))
	_, err := s.Watch(ctx, v, a)
	check(t, err)
	n, err := s.Viewers(ctx, b, g.ID)
	check(t, err)
	if n != 1 {
		t.Fatal(n)
	}
	must(t, s, g.turn().ID, Command{Type: "roll", Version: g.Version, GameID: g.ID})
	var valid bool
	check(t, s.pool.QueryRow(ctx, `select count(*)=1 and bool_and(payload='{"type":"watch"}'::jsonb) from outbox where watch_id=$1`, g.ID).Scan(&valid))
	if !valid {
		t.Fatal("содержимое события")
	}
	check(t, s.SetPrivacy(ctx, a, Privacy{"friends", "friends"}))
	n, err = s.Viewers(ctx, b, g.ID)
	check(t, err)
	if n != 0 {
		t.Fatal(n)
	}
	check(t, s.StopWatching(ctx, v))
}

func TestВсеСочетанияДоступа(t *testing.T) {
	s := New(testdb.New(t))
	a, b, v := player(t, s, false), player(t, s, false), player(t, s, false)
	modes := []string{"all", "friends", "nobody"}
	for _, relation := range []string{"stranger", "friend", "blocked"} {
		if relation == "friend" {
			friends(t, s, a, v)
		}
		if relation == "blocked" {
			must(t, s, v, Command{Type: "block", PlayerID: b})
		}
		for _, owner := range modes {
			for _, opponent := range modes {
				check(t, s.SetPrivacy(ctx, a, Privacy{owner, opponent}))
				check(t, s.SetPrivacy(ctx, b, Privacy{opponent, owner}))
				for _, live := range []bool{false, true} {
					var got bool
					check(t, s.pool.QueryRow(ctx, "select can_view($1,$2,$3,$4)", v, a, b, live).Scan(&got))
					x, y := owner, opponent
					if !live {
						x, y = y, x
					}
					want := relation != "blocked" && y != "nobody" && (x == "all" || x == "friends" && relation == "friend")
					if got != want {
						t.Fatal(relation, x, y, live, got)
					}
				}
			}
		}
	}
}
