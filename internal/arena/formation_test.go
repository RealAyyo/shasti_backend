package arena

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func formationRoom(t *testing.T, s *Service, a, b string, x, y bool) View {
	t.Helper()
	r := must(t, s, a, Command{Type: "create_room"})
	must(t, s, b, Command{Type: "join_room", Code: r.Code})
	must(t, s, a, Command{Type: "ready", GameID: r.GameID, Formations: x})
	must(t, s, b, Command{Type: "ready", GameID: r.GameID, Formations: y})
	return view(t, s, a, r.GameID)
}

func TestСогласованиеСтарта(t *testing.T) {
	s := New(testdb.New(t))
	for mask := range 4 {
		x, y := mask&1 != 0, mask&2 != 0
		a, b := player(t, s, true), player(t, s, true)
		r := formationRoom(t, s, a, b, x, y)
		a, b = player(t, s, true), player(t, s, true)
		must(t, s, a, Command{Type: "queue", Formations: x})
		must(t, s, b, Command{Type: "queue", Formations: y})
		check(t, s.Pair(ctx))
		c, err := s.Current(ctx, a)
		check(t, err)
		for _, g := range []View{r, *c.Game} {
			if g.Status != "active" || g.State.Preparing != (x && y) || g.White.Ready || g.Black.Ready {
				t.Fatal(mask, g)
			}
			if !g.State.Preparing && g.State.Board != game.New(*g.Started).Board {
				t.Fatal("изменён старый старт")
			}
		}
	}
	for _, enabled := range []bool{false, true} {
		a := player(t, s, true)
		must(t, s, a, Command{Type: "queue", Blitz: true, Formations: enabled})
		_, err := s.pool.Exec(ctx, "update seats set bot_after=now()-interval '1 second' where player_id=$1", a)
		check(t, err)
		check(t, s.Pair(ctx))
		c, err := s.Current(ctx, a)
		check(t, err)
		g := c.Game
		if g == nil || g.State.Preparing != enabled || g.player(a).Ready || (g.White.Ready || g.Black.Ready) != enabled {
			t.Fatal(c)
		}
		if enabled {
			if !g.next.Equal(g.State.Deadline) {
				t.Fatal("бот запланировал бросок")
			}
			must(t, s, a, Command{Type: "formation", GameID: g.ID, Formation: "attack"})
			assertOpening(t, s, a, g.ID, 10)
		}
	}
}

func assertOpening(t *testing.T, s *Service, a, id string, seconds int) View {
	t.Helper()
	g := view(t, s, a, id)
	steps, err := s.Replay(ctx, a, id)
	check(t, err)
	if len(steps) != 1 || steps[0].Kind != "start" || steps[0].Version != g.Version || steps[0].State != *g.State || g.State.Preparing || g.White.Ready || g.Black.Ready || g.State.MoveNumber != 1 || !g.State.Deadline.Equal(steps[0].At.Add(time.Duration(seconds)*time.Second)) {
		t.Fatal(g, steps)
	}
	return g
}

func TestСкрытиеВыбораИВосстановление(t *testing.T) {
	s := New(testdb.New(t))
	a, b, v := player(t, s, false), player(t, s, false), player(t, s, false)
	g := formationRoom(t, s, a, b, true, true)
	if !g.State.Preparing || g.State.Deadline.Sub(*g.Started) != 15*time.Second {
		t.Fatal(g)
	}
	w, k := g.White.ID, g.Black.ID
	bad := func(actor string, c Command) {
		t.Helper()
		c.ID, c.GameID, c.Version = key(), g.ID, g.Version
		if _, err := s.Do(ctx, actor, c); err == nil {
			t.Fatal(c.Type)
		}
	}
	bad(w, Command{Type: "roll"})
	bad(w, Command{Type: "move", From: "D2", To: "E3"})
	bad(v, Command{Type: "formation", Formation: "classic"})
	bad(w, Command{Type: "formation", Formation: "bad"})
	c := Command{ID: key(), GameID: g.ID, Type: "formation", Formation: "attack"}
	receipt := must(t, s, w, c)
	if receipt.Version != g.Version+1 || must(t, s, w, c) != receipt {
		t.Fatal(receipt)
	}
	bad(w, Command{Type: "formation", Formation: "fortress"})
	check(t, s.Presence(ctx, w, false))
	s = New(s.pool)
	current, err := s.Current(ctx, w)
	check(t, err)
	check(t, s.SetPrivacy(ctx, w, Privacy{"all", "friends"}))
	watch, err := s.Watch(ctx, v, w)
	check(t, err)
	for _, x := range []View{*current.Game, watch.Game, view(t, s, k, g.ID)} {
		raw, err := json.Marshal(x)
		check(t, err)
		if !x.White.Ready || x.Black.Ready || x.Version != receipt.Version || x.State.Board != [64]game.Piece{} || !x.State.Deadline.Equal(g.State.Deadline) || strings.Contains(string(raw), "attack") || !strings.Contains(string(raw), `"legal":[]`) {
			t.Fatal(string(raw))
		}
	}
	var count int
	check(t, s.pool.QueryRow(ctx, `select count(*) from outbox where payload->>'type'='game' and (payload::text like '%attack%' or payload::text like '%pawn%' or payload#>>'{game,legal}' is distinct from '[]') and payload#>>'{game,status}'='active'`).Scan(&count))
	if count != 0 {
		t.Fatal("утечка в событии")
	}
	if _, err = s.Replay(ctx, w, g.ID); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	check(t, s.Presence(ctx, w, true))
	must(t, s, k, Command{Type: "formation", GameID: g.ID, Version: g.Version, Formation: "fortress"})
	open := assertOpening(t, s, w, g.ID, 30)
	if open.Version != g.Version+2 || open.State.Board[13] != game.WhitePawn || open.State.Board[57] != game.BlackPawn || must(t, s, w, c) != receipt {
		t.Fatal(open)
	}
}

func TestОдновременныйВыборИДедлайн(t *testing.T) {
	s := New(testdb.New(t))
	for mode := range 3 {
		a, b := player(t, s, true), player(t, s, true)
		g := formationRoom(t, s, a, b, true, true)
		if mode == 1 {
			must(t, s, g.White.ID, Command{Type: "formation", GameID: g.ID, Formation: "attack"})
		}
		if mode != 0 {
			g.State.Deadline = time.Now().UTC().Add(-time.Minute)
			_, err := s.pool.Exec(ctx, "update games set position=$1,next_at=$2 where id=$3", g.State, g.State.Deadline, g.ID)
			check(t, err)
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		for _, actor := range []string{g.White.ID, g.Black.ID} {
			wg.Go(func() {
				<-start
				_, err := s.Do(ctx, actor, Command{ID: key(), GameID: g.ID, Type: "formation", Formation: "attack", Version: g.Version})
				if mode == 0 && err != nil || mode != 0 && !errors.Is(err, ErrConflict) {
					t.Error(mode, err)
				}
			})
		}
		for range 3 {
			wg.Go(func() {
				<-start
				if err := s.Tick(ctx, g.ID); err != nil {
					t.Error(err)
				}
			})
		}
		close(start)
		wg.Wait()
		open := assertOpening(t, s, a, g.ID, 20)
		if (open.State.Board[13] == game.WhitePawn) != (mode != 2) || (open.State.Board[50] == game.BlackPawn) != (mode == 0) || open.State.White.Timeouts != 0 || (open.State.Board[63] == game.BlackPawn) != (mode != 0) {
			t.Fatal(mode, open.State)
		}
	}
}

func TestОшибкаРаскрытияОткатываетВыбор(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, true), player(t, s, true)
	g := formationRoom(t, s, a, b, true, true)
	r := must(t, s, a, Command{Type: "formation", GameID: g.ID, Formation: "attack"})
	_, err := s.pool.Exec(ctx, `create trigger stop_start before insert on game_steps for each row execute function protect_replay()`)
	check(t, err)
	c := Command{ID: key(), Type: "formation", GameID: g.ID, Formation: "fortress"}
	if _, err := s.Do(ctx, b, c); err == nil {
		t.Fatal("нет отката")
	}
	after := view(t, s, a, g.ID)
	if after.Version != r.Version || !after.State.Preparing || !after.player(a).Ready || after.player(b).Ready {
		t.Fatal(after)
	}
	_, err = s.pool.Exec(ctx, "drop trigger stop_start on game_steps")
	check(t, err)
	must(t, s, b, c)
	assertOpening(t, s, a, g.ID, 20)
}

func TestСдачаДоРаскрытия(t *testing.T) {
	s := New(testdb.New(t))
	g := formationRoom(t, s, player(t, s, true), player(t, s, true), true, true)
	r := must(t, s, g.White.ID, Command{Type: "formation", GameID: g.ID, Formation: "attack"})
	must(t, s, g.Black.ID, Command{Type: "resign", GameID: g.ID, Version: r.Version})
	steps, err := s.Replay(ctx, g.White.ID, g.ID)
	check(t, err)
	if len(steps) != 2 || steps[0].Kind != "start" || steps[0].State.Board[0] != game.WhitePawn || steps[1].State.Winner != game.White || steps[1].State.Board != steps[0].State.Board {
		t.Fatal(steps)
	}
	var active int
	check(t, s.pool.QueryRow(ctx, `select count(*) from outbox where payload#>>'{game,status}'='active' and (payload#>>'{game,version}')::int>$1`, r.Version).Scan(&active))
	if active != 0 {
		t.Fatal("промежуточный старт при сдаче")
	}
}
