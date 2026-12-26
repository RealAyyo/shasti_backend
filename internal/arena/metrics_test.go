package arena

import (
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/testdb"
)

func TestSearchOutcomes(t *testing.T) {
	p := testdb.New(t)
	s := New(p)
	a, b := player(t, s, false), player(t, s, false)
	queue := func(id string) {
		_, err := s.Do(ctx, id, Command{Type: "queue", ID: key()})
		check(t, err)
	}
	queue(a)
	cancel := Command{Type: "cancel_queue", ID: key()}
	for range 2 {
		_, err := s.Do(ctx, a, cancel)
		check(t, err)
	}
	queue(a)
	_, err := p.Exec(ctx, "update seats set online_until=now()-interval '2 minutes'")
	check(t, err)
	check(t, s.due(ctx))
	queue(a)
	queue(b)
	check(t, s.Pair(ctx))
	queue(player(t, s, true))
	_, err = p.Exec(ctx, "update seats set bot_after=now()-interval '1 second' where game_id is null")
	check(t, err)
	check(t, s.Pair(ctx))
	for range 2 {
		check(t, s.sample(ctx))
	}
	var cancelN, expired, bot, human, samples int
	err = p.QueryRow(ctx, `select count(*) filter(where outcome='cancel'),count(*) filter(where outcome='expired'),
 count(*) filter(where outcome='bot'),count(*) filter(where outcome='human'),
 (select count(*) from online_samples) from search_outcomes`).Scan(&cancelN, &expired, &bot, &human, &samples)
	check(t, err)
	if cancelN != 1 || expired != 1 || bot != 1 || human != 2 || samples != 1 {
		t.Fatal(cancelN, expired, bot, human, samples)
	}
}

func TestSearchRollback(t *testing.T) {
	p := testdb.New(t)
	s := New(p)
	a := player(t, s, false)
	_, err := s.Do(ctx, a, Command{Type: "queue", ID: key()})
	check(t, err)
	tx, err := p.Begin(ctx)
	check(t, err)
	_, err = execute(ctx, tx, a, Command{Type: "cancel_queue"})
	check(t, err)
	check(t, tx.Rollback(ctx))
	var seats, results int
	check(t, p.QueryRow(ctx, "select (select count(*) from seats),(select count(*) from search_outcomes)").Scan(&seats, &results))
	if seats != 1 || results != 0 {
		t.Fatal(seats, results)
	}
}
