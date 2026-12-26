package arena

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func ratedGame(t *testing.T, s *Service, a, b string) View {
	t.Helper()
	for _, id := range []string{a, b} {
		must(t, s, id, Command{Type: "queue", Rated: true})
	}
	check(t, s.Pair(ctx))
	c, err := s.Current(ctx, a)
	check(t, err)
	if c.Game == nil || !c.Game.Rated || c.Game.State.TurnSeconds != 15 {
		t.Fatal(c)
	}
	return *c.Game
}

func TestЛимитПриглашенияИРеванша(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	friends(t, s, a, b)
	cmd := Command{ID: key(), Type: "invite", PlayerID: b, TurnSeconds: 10}
	for _, expected := range []int{10, 10, 20} {
		r := must(t, s, a, cmd)
		if must(t, s, a, cmd) != r {
			t.Fatal("повтор")
		}
		if cmd.Type == "invite" {
			cmd.TurnSeconds = 20
			if _, err := s.Do(ctx, a, cmd); !errors.Is(err, ErrConflict) {
				t.Fatal(err)
			}
		}
		for _, actor := range []string{a, b} {
			list, err := s.Social(ctx, actor)
			check(t, err)
			if len(list) != 1 || list[0].InviteTurnSeconds != expected {
				t.Fatal(list)
			}
		}
		joined := must(t, s, b, Command{Type: "accept_invite", InviteID: r.InviteID, PlayerID: a})
		for _, actor := range []string{a, b} {
			list, err := s.Social(ctx, actor)
			check(t, err)
			if list[0].InviteTurnSeconds != 0 || view(t, s, actor, joined.GameID).TurnSeconds != expected {
				t.Fatal(list)
			}
			must(t, s, actor, Command{Type: "ready", GameID: joined.GameID})
		}
		g := view(t, s, a, joined.GameID)
		if g.Rated || g.State.TurnSeconds != expected || g.State.ClockVersion != 2 {
			t.Fatal(g)
		}
		roll := Command{ID: key(), GameID: g.ID, Type: "roll", Version: g.Version}
		first := must(t, s, g.White.ID, roll)
		check(t, s.Tick(ctx, g.ID))
		if must(t, s, g.White.ID, roll) != first {
			t.Fatal("повтор броска")
		}
		steps, err := s.Replay(ctx, a, g.ID)
		check(t, err)
		if len(steps) != 2 || !steps[1].State.Deadline.Equal(steps[1].At.Add(time.Duration(expected)*time.Second+650*time.Millisecond)) {
			t.Fatal(steps)
		}
		must(t, s, a, Command{Type: "resign", GameID: g.ID, Version: first.Version})
		if cmd.Type == "rematch" {
			_, err = s.pool.Exec(ctx, "update games set position=jsonb_set(position,'{turn_seconds}','30') where id=$1", g.ID)
			check(t, err)
		}
		cmd = Command{ID: key(), Type: "rematch", GameID: g.ID, PlayerID: b}
	}
}

func TestЛимитКомнатыПоКоду(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	r := must(t, s, a, Command{Type: "create_room", TurnSeconds: 10})
	must(t, s, b, Command{Type: "join_room", Code: r.Code})
	for _, id := range []string{a, b} {
		c, err := s.Current(ctx, id)
		check(t, err)
		if c.Game.TurnSeconds != 10 || c.Game.State != nil {
			t.Fatal(c)
		}
		must(t, s, id, Command{Type: "ready", GameID: r.GameID, Formations: true})
	}
	g := view(t, s, b, r.GameID)
	if g.Rated || !g.State.Preparing || g.State.TurnSeconds != 10 || g.State.Deadline.Sub(*g.Started) != 15*time.Second {
		t.Fatal(g)
	}
}

func TestГонкаВзятияСПовторомИТаймером(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	g.State.Board = [64]game.Piece{0: game.WhitePawn, 9: game.BlackPawn, 27: game.BlackPawn}
	g.State.Dice = [2]int{1, 2}
	_, err := s.pool.Exec(ctx, "update games set position=$1 where id=$2", g.State, g.ID)
	check(t, err)
	c := Command{Type: "move", ID: key(), GameID: g.ID, Version: g.Version, From: "A1", To: "C3"}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range 4 {
		wg.Go(func() {
			<-start
			if err := s.Tick(ctx, g.ID); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			<-start
			r, err := s.Do(ctx, g.White.ID, c)
			if err != nil || r.Version != g.Version+1 {
				t.Error(r, err)
			}
		})
	}
	close(start)
	wg.Wait()
	after := view(t, s, b, g.ID)
	want := g.State.Deadline.Add(3 * time.Second)
	if after.Version != g.Version+1 || after.State.ForcedFrom != "C3" || !after.State.Deadline.Equal(want) || !after.next.Equal(want) {
		t.Fatal(after)
	}
}

func TestЛимитОбычнойОчереди(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	for _, id := range []string{a, b} {
		must(t, s, id, Command{Type: "queue"})
	}
	check(t, s.Pair(ctx))
	c, err := s.Current(ctx, a)
	check(t, err)
	if c.Game == nil || c.Game.Rated || c.Game.State.TurnSeconds != 30 || c.Game.State.Deadline.Sub(*c.Game.Started) != 30*time.Second {
		t.Fatal(c)
	}
}
