package arena

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestКомнатаОбновляетГотовностьИРейтинг(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	r := must(t, s, a, Command{Type: "create_room"})
	must(t, s, a, Command{Type: "ready", GameID: r.GameID})
	must(t, s, b, Command{Type: "join_room", Code: r.Code})
	before := view(t, s, b, r.GameID)
	check(t, s.Presence(ctx, a, false))
	after := view(t, s, b, r.GameID)
	if after.Version != before.Version+1 || after.White.Ready {
		t.Fatal("missed offline event")
	}
	var count int
	check(t, s.pool.QueryRow(ctx, `select count(*) from outbox where player_id=$1 and (payload->'game'->>'version')::int=$2`, b, after.Version).Scan(&count))
	if count != 1 {
		t.Fatal("ready change not published")
	}
	check(t, s.Presence(ctx, a, true))
	// Simulate a previous game finishing while the host's new room was created.
	_, err := s.pool.Exec(ctx, "update players set rating=7 where id=$1", a)
	check(t, err)
	must(t, s, a, Command{Type: "ready", GameID: r.GameID})
	start := must(t, s, b, Command{Type: "ready", GameID: r.GameID})
	must(t, s, a, Command{Type: "resign", GameID: r.GameID, Version: start.Version})
	v := view(t, s, b, r.GameID)
	if v.Rated || v.player(a).Rating != 7 || v.player(a).Delta != 0 || v.player(b).Delta != 0 {
		t.Fatal(v)
	}
	p, err := s.History(ctx, a, "", 1)
	check(t, err)
	if len(p.Games) != 1 || p.Games[0].Reason != "resign" || p.Games[0].Winner != v.State.Winner {
		t.Fatal(p)
	}
}

func TestТаймерСрабатываетРовноОдинРазПослеРестарта(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	g.State.Dice = [2]int{1, 2}
	g.State.Deadline = time.Now().UTC().Add(-time.Second)
	_, err := s.pool.Exec(ctx, "update games set position=$1,next_at=$2 where id=$3", g.State, g.State.Deadline, g.ID)
	check(t, err)
	if _, err = s.Do(ctx, g.White.ID, Command{Type: "roll", GameID: g.ID, Version: g.Version, ID: key()}); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := New(s.pool).due(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	current := view(t, s, a, g.ID)
	if current.Version != g.Version+1 || current.State.Turn != game.Black || current.State.White.Timeouts != 1 || !current.State.Deadline.Equal(g.State.Deadline.Add(20*time.Second)) {
		t.Fatal(current)
	}
	if current.State.Board == g.State.Board {
		t.Fatal("тайм-аут пропустил ход")
	}
	current.State.Dice = [2]int{1, 2}
	current.State.MoveNumber = 120
	current.State.Deadline = time.Now().UTC().Add(-time.Second)
	_, err = s.pool.Exec(ctx, "update games set position=$1,next_at=$2 where id=$3", current.State, current.State.Deadline, g.ID)
	check(t, err)
	check(t, s.due(ctx))
	final := view(t, s, a, g.ID)
	if final.Status != "finished" || final.State.Winner != "" || final.State.Reason != "move_limit" {
		t.Fatal(final)
	}
	steps, err := s.Replay(ctx, a, g.ID)
	check(t, err)
	if len(steps) != 3 || steps[1].Kind != "timeout" || steps[1].State.Board != current.State.Board || steps[2].State != *final.State {
		t.Fatal(steps)
	}
	var changed int
	check(t, s.pool.QueryRow(ctx, "select count(*) from players where rating<>1000 or wins+losses>0").Scan(&changed))
	if changed != 0 {
		t.Fatal("draw changed stats")
	}
}

func TestПараллельныеПоискиСоблюдаютПорядокИОтмену(t *testing.T) {
	s := New(testdb.New(t))
	ids := make([]string, 12)
	for i := range ids {
		ids[i] = player(t, s, false)
		must(t, s, ids[i], Command{Type: "queue", Rated: true})
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if err := New(s.pool).Pair(ctx); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	check(t, s.Pair(ctx))
	for i := 0; i < len(ids); i += 2 {
		c, err := s.Current(ctx, ids[i])
		check(t, err)
		if c.Status != "active" || !c.Game.includes(ids[i+1]) {
			t.Fatal(c, i)
		}
	}
	a := player(t, s, true)
	must(t, s, a, Command{Type: "queue"})
	must(t, s, a, Command{Type: "cancel_queue"})
	r := must(t, s, a, Command{Type: "create_room"})
	must(t, s, a, Command{Type: "cancel_room", GameID: r.GameID})
	must(t, s, a, Command{Type: "queue"})
	_, err := s.pool.Exec(ctx, "update seats set online_until=now()-interval '61 seconds' where player_id=$1", a)
	check(t, err)
	check(t, s.due(ctx))
	c, err := s.Current(ctx, a)
	check(t, err)
	if c.Status != "idle" {
		t.Fatal(c)
	}
}

func TestПодборСовпадаетПриОбратнойРазницеРейтингов(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct{ wait, limit int }{{0, 100}, {19, 100}, {20, 250}, {39, 250}, {40, 500}} {
		for _, delta := range []int{-1, 0, 1} {
			a, b := 1000+tc.limit+delta, 1000
			since := now.Add(-time.Duration(tc.wait) * time.Second)
			if fits(a, b, since, now) != (delta <= 0) || fits(a, b, since, now) != fits(b, a, since, now) {
				t.Fatalf("age=%d a=%d b=%d", tc.wait, a, b)
			}
		}
	}
}

func TestЭмоцииИзДругойПартииНедоступны(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c, d := player(t, s, true), player(t, s, true), player(t, s, true), player(t, s, true)
	g := room(t, s, a, b)
	own := room(t, s, c, d)
	_, err := s.Do(ctx, c, Command{ID: key(), Type: "emotion", GameID: g.ID, Emotion: "wave"})
	if !errors.Is(err, ErrMissing) {
		t.Fatalf("foreign emotion: %v", err)
	}
	must(t, s, c, Command{Type: "emotion", GameID: own.ID, Emotion: "wave"})
}
