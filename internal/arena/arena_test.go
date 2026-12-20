package arena

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/RealAyyo/shasti_backend/internal/realtime"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
	"github.com/jackc/pgx/v5"
)

var ctx = context.Background()
var seq atomic.Int64

func key() string { return fmt.Sprintf("mobile-action-%010d", seq.Add(1)) }
func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func player(t *testing.T, s *Service, guest bool) string {
	t.Helper()
	var id string
	n := fmt.Sprint("Player", seq.Add(1))
	var email *string
	if !guest {
		v := strings.ToLower(n) + "@example.test"
		email = &v
	}
	check(t, s.pool.QueryRow(ctx, "insert into players(name,email) values($1,$2) returning id", n, email).Scan(&id))
	return id
}

func must(t *testing.T, s *Service, id string, c Command) Receipt {
	t.Helper()
	if c.ID == "" {
		c.ID = key()
	}
	r, err := s.Do(ctx, id, c)
	check(t, err)
	return r
}

func view(t *testing.T, s *Service, actor, gameID string) View {
	t.Helper()
	v, err := s.Game(ctx, actor, gameID)
	check(t, err)
	return v
}

func room(t *testing.T, s *Service, a, b string) View {
	t.Helper()
	r := must(t, s, a, Command{Type: "create_room"})
	if len(r.Code) != 8 {
		t.Fatal("room code length")
	}
	must(t, s, b, Command{Type: "join_room", Code: r.Code})
	must(t, s, a, Command{Type: "ready", GameID: r.GameID})
	must(t, s, b, Command{Type: "ready", GameID: r.GameID})
	g := view(t, s, a, r.GameID)
	if g.Status != "active" || g.State.Turn != game.White {
		t.Fatal(g)
	}
	return g
}

func TestОчередьИКомнатаВзаимоисключающие(t *testing.T) {
	s := New(testdb.New(t))
	a := player(t, s, true)
	if _, err := s.Do(ctx, a, Command{ID: key(), Type: "queue", Rated: true}); err == nil {
		t.Fatal("guest ranked")
	}
	var winners atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 10 {
		wg.Go(func() {
			<-start
			_, err := s.Do(ctx, a, Command{ID: key(), Type: []string{"queue", "create_room"}[i%2]})
			if err == nil {
				winners.Add(1)
			} else if !errors.Is(err, ErrBusy) {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatal(winners.Load())
	}
}

func TestОднаКомандаОднаВерсияОдинРезультат(t *testing.T) {
	s := New(testdb.New(t))
	a, b, other := player(t, s, false), player(t, s, false), player(t, s, false)
	g := ratedGame(t, s, a, b)
	if !g.Rated {
		t.Fatal("two accounts must be rated")
	}
	c := Command{ID: key(), Type: "roll", GameID: g.ID, Version: g.Version}
	if _, err := s.Do(ctx, other, c); err == nil {
		t.Fatal("outsider roll")
	}
	if _, err := s.Game(ctx, other, g.ID); err == nil {
		t.Fatal("private game")
	}
	if _, err := s.Do(ctx, g.Black.ID, c); err == nil {
		t.Fatal("wrong turn")
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			r, err := s.Do(ctx, g.White.ID, c)
			if err != nil || r.Version != g.Version+1 {
				t.Errorf("%v %v", r, err)
			}
		})
	}
	wg.Wait()
	c.Type = "resign"
	if _, err := s.Do(ctx, g.White.ID, c); err == nil {
		t.Fatal("id reused for another action")
	}
	c.ID = key()
	if _, err := s.Do(ctx, g.White.ID, c); err == nil {
		t.Fatal("stale version")
	}
	g = view(t, s, a, g.ID)
	m := g.Legal[0]
	must(t, s, g.White.ID, Command{Type: "move", GameID: g.ID, Version: g.Version, From: m.From, To: m.To})
	g = view(t, s, a, g.ID)
	if g.State.Turn != game.Black {
		t.Fatal(g.State)
	}
	var applied atomic.Int32
	for i := range 8 {
		wg.Go(func() {
			_, err := s.Do(ctx, []string{a, b}[i%2], Command{ID: key(), Type: "resign", GameID: g.ID, Version: g.Version})
			if err == nil {
				applied.Add(1)
			} else if !errors.Is(err, ErrConflict) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if applied.Load() != 1 {
		t.Fatal(applied.Load())
	}
	g = view(t, s, a, g.ID)
	if g.Status != "finished" || g.State.Reason != "resign" {
		t.Fatal(g)
	}
	var wins, losses, minR, maxR int
	check(t, s.pool.QueryRow(ctx, "select sum(wins),sum(losses),min(rating),max(rating) from players").Scan(&wins, &losses, &minR, &maxR))
	if wins != 1 || losses != 1 || minR != 975 || maxR != 1025 {
		t.Fatal(wins, losses, minR, maxR)
	}
	steps, err := s.Replay(ctx, b, g.ID)
	check(t, err)
	if len(steps) != 4 || !reflect.DeepEqual(steps[len(steps)-1].State, *g.State) {
		t.Fatal(steps)
	}
	restored := steps[0].State
	check(t, restored.Roll(steps[1].State.Dice, steps[1].At))
	check(t, restored.Play(m, steps[2].At))
	restored.Lose(g.State.Winner.Other(), "resign")
	if !reflect.DeepEqual(restored, *g.State) {
		t.Fatal("replay does not restore final state", restored, g.State)
	}
	if _, err = s.Replay(ctx, other, g.ID); err == nil {
		t.Fatal("outsider replay")
	}
}

func TestИсторияБезПропусковПослеРегистрации(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, true), player(t, s, false)
	var ids []string
	for range 7 {
		g := room(t, s, a, b)
		if g.Rated {
			t.Fatal("guest rated")
		}
		must(t, s, b, Command{Type: "resign", GameID: g.ID, Version: g.Version})
		ids = append(ids, g.ID)
	}
	_, err := s.pool.Exec(ctx, "update players set email='member@example.test' where id=$1", a)
	check(t, err)
	_, err = s.pool.Exec(ctx, "update games set finished_at='2026-01-01 10:00:00+05'")
	check(t, err)
	slices.Sort(ids)
	slices.Reverse(ids)
	for limit := 1; limit <= 8; limit++ {
		var got []string
		cursor := ""
		for {
			p, err := s.History(ctx, a, cursor, limit)
			check(t, err)
			for _, v := range p.Games {
				got = append(got, v.ID)
			}
			if p.Next == "" {
				break
			}
			if len(got) > len(ids) {
				t.Fatal("cursor loop")
			}
			cursor = p.Next
		}
		if !slices.Equal(ids, got) {
			t.Fatal(got, ids)
		}
	}
}

func TestГотовностьПрисутствиеИПерезапуск(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	r := must(t, s, a, Command{Type: "create_room"})
	must(t, s, b, Command{Type: "join_room", Code: r.Code})
	must(t, s, a, Command{Type: "ready", GameID: r.GameID})
	check(t, s.Presence(ctx, a, false))
	check(t, s.Presence(ctx, a, true))
	must(t, s, b, Command{Type: "ready", GameID: r.GameID})
	if view(t, s, a, r.GameID).Status != "waiting" {
		t.Fatal("lost ready reset")
	}
	must(t, s, a, Command{Type: "ready", GameID: r.GameID})
	_, err := s.pool.Exec(ctx, "update seats set online_until=now()-interval '61 seconds' where player_id=$1", b)
	check(t, err)
	s = New(s.pool)
	check(t, s.Presence(ctx, b, true))
	check(t, s.Tick(ctx, r.GameID))
	g := view(t, s, b, r.GameID)
	if g.Status != "finished" || g.State.Reason != "disconnect" {
		t.Fatal(g)
	}
	cur, err := s.Current(ctx, b)
	check(t, err)
	if cur.Status != "idle" {
		t.Fatal(cur)
	}
}

func TestПодборИРейтинговыйБот(t *testing.T) {
	s := New(testdb.New(t))
	a, b, c := player(t, s, false), player(t, s, false), player(t, s, false)
	for _, id := range []string{a, b, c} {
		must(t, s, id, Command{Type: "queue", Rated: true})
	}
	check(t, s.Presence(ctx, a, false))
	check(t, s.Pair(ctx))
	for _, id := range []string{b, c} {
		cur, err := s.Current(ctx, id)
		check(t, err)
		if cur.Status != "active" || !cur.Game.Rated || cur.Game.State.TurnSeconds != 10 {
			t.Fatal(cur)
		}
	}
	var delay float64
	check(t, s.pool.QueryRow(ctx, "select extract(epoch from bot_after-entered_at) from seats where player_id=$1", a).Scan(&delay))
	if delay < 20 || delay > 30 {
		t.Fatal(delay)
	}
	_, err := s.pool.Exec(ctx, "update seats set bot_after=now()-interval '1 second' where player_id=$1", a)
	check(t, err)
	check(t, s.Pair(ctx))
	cur, err := s.Current(ctx, a)
	check(t, err)
	if cur.Status != "queue" {
		t.Fatal(cur)
	}
	check(t, s.Presence(ctx, a, true))
	check(t, s.Pair(ctx))
	cur, err = s.Current(ctx, a)
	check(t, err)
	if cur.Status != "active" || !cur.Game.Rated || cur.Game.State.TurnSeconds != 10 {
		t.Fatal(cur)
	}
	g := cur.Game
	data, _ := json.Marshal(g)
	if strings.Contains(strings.ToLower(string(data)), "bot_") || strings.Contains(string(data), "is_bot") {
		t.Fatal(string(data))
	}
	if g.White.ID == a {
		must(t, s, a, Command{Type: "roll", GameID: g.ID, Version: g.Version})
		v := view(t, s, a, g.ID)
		m := v.Legal[0]
		must(t, s, a, Command{Type: "move", GameID: g.ID, Version: v.Version, From: m.From, To: m.To})
	}
	for range 2 {
		_, err := s.pool.Exec(ctx, "update games set next_at=now()-interval '1 second' where id=$1", g.ID)
		check(t, err)
		check(t, s.Tick(ctx, g.ID))
	}
	v := view(t, s, a, g.ID)
	if (v.State.Turn == game.White) != (v.White.ID == a) {
		t.Fatal(v)
	}
	must(t, s, a, Command{Type: "resign", GameID: v.ID, Version: v.Version})
	var rating, losses int
	check(t, s.pool.QueryRow(ctx, "select rating,losses from players where id=$1", a).Scan(&rating, &losses))
	if rating >= 1000 || losses != 1 {
		t.Fatal(rating, losses)
	}
}

type publisher struct {
	fail   bool
	events []realtime.Event
}

func (p *publisher) Publish(_ context.Context, e []realtime.Event) error {
	if p.fail {
		return errors.New("offline")
	}
	p.events = append(p.events, e...)
	return nil
}

func TestЭмоцииИДоставкаПослеФиксации(t *testing.T) {
	s := New(testdb.New(t))
	a, b, z := player(t, s, true), player(t, s, true), player(t, s, true)
	g := room(t, s, a, b)
	c := Command{ID: key(), Type: "emotion", GameID: g.ID, Emotion: "smile"}
	if _, err := s.Do(ctx, z, c); err == nil {
		t.Fatal("outsider")
	}
	must(t, s, a, c)
	must(t, s, a, c)
	c.ID = key()
	if _, err := s.Do(ctx, a, c); !errors.Is(err, ErrLimited) {
		t.Fatal(err)
	}
	p := &publisher{fail: true}
	if _, err := s.Flush(ctx, p); err == nil {
		t.Fatal("publication failure lost")
	}
	_, err := s.pool.Exec(ctx, "update outbox set available_at=now()")
	check(t, err)
	p.fail = false
	_, err = s.Flush(ctx, p)
	check(t, err)
	count := 0
	for _, e := range p.events {
		if e.PlayerID == z {
			t.Fatal(e)
		}
		if strings.Contains(string(e.Data), "smile") && e.PlayerID == b {
			count++
		}
	}
	if count != 1 {
		t.Fatal(count)
	}
}

func TestОткатИПовторКонфликтов(t *testing.T) {
	s := New(testdb.New(t))
	a, b := player(t, s, false), player(t, s, false)
	g := ratedGame(t, s, a, b)
	c := Command{ID: key(), Type: "resign", GameID: g.ID, Version: g.Version}
	rng := rand.New(rand.NewPCG(42, 1))
	runs, _ := strconv.Atoi(os.Getenv("FC_RUNS_PG"))
	for i := range max(6, runs) {
		table := []string{"players", "outbox", "game_steps"}[(i+rng.IntN(2))%3]
		_, err := s.pool.Exec(ctx, fmt.Sprintf("create or replace function fail() returns trigger language plpgsql as $$begin raise exception 'injected';end;$$; create trigger fail before insert or update on %s for each row execute function fail()", table))
		check(t, err)
		if _, err := s.Do(ctx, a, c); err == nil || !strings.Contains(err.Error(), "injected") {
			t.Fatalf("seed 42, run %d: %v", i, err)
		}
		_, err = s.pool.Exec(ctx, "drop trigger fail on "+table)
		check(t, err)
		if view(t, s, b, g.ID).Status != "active" {
			t.Fatal("partial result")
		}
		var losses int
		check(t, s.pool.QueryRow(ctx, "select sum(losses) from players").Scan(&losses))
		if losses != 0 {
			t.Fatal(losses)
		}
	}
	for _, code := range []string{"40P01", "40001"} {
		_, err := s.pool.Exec(ctx, fmt.Sprintf("create sequence retry_seq;create or replace function fail() returns trigger language plpgsql as $$begin if nextval('retry_seq')=1 then raise exception 'conflict' using errcode='%s'; end if;return new;end;$$;create trigger fail before insert on receipts for each row execute function fail()", code))
		check(t, err)
		must(t, s, player(t, s, true), Command{Type: "queue"})
		_, err = s.pool.Exec(ctx, "drop trigger fail on receipts; drop sequence retry_seq")
		check(t, err)
	}
	must(t, s, a, c)
}

func TestПодборСовпадаетСМоделью(t *testing.T) {
	now := time.Now()
	rng := rand.New(rand.NewPCG(113, 44))
	runs, _ := strconv.Atoi(os.Getenv("FC_RUNS"))
	matched := 0
	for range max(1000, runs) {
		age := []int{0, 19, 20, 39, 40, 55}[rng.IntN(6)]
		diff := []int{0, 99, 100, 101, 250, 251, 500, 501}[rng.IntN(8)]
		limit := 100
		if age >= 40 {
			limit = 500
		} else if age >= 20 {
			limit = 250
		}
		if diff <= limit {
			matched++
		}
		if fits(1000, 1000+diff, now.Add(-time.Duration(age)*time.Second), now) != (diff <= limit) {
			t.Fatalf("seed 113/44 age=%d diff=%d", age, diff)
		}
	}
	t.Logf("eligible %d / %d", matched, max(1000, runs))
}

func TestСхемаИНеизменяемостьИстории(t *testing.T) {
	pool := testdb.New(t)
	for _, q := range []string{
		"select count(*) from information_schema.columns where table_schema=current_schema() and data_type in ('timestamp without time zone','real','double precision')",
		"select count(*) from pg_attribute a join pg_class t on a.attrelid=t.oid where t.relnamespace=current_schema()::regnamespace and t.relkind='r' and right(a.attname,3)='_id' and not exists(select from pg_constraint c where c.conrelid=t.oid and c.contype='f' and a.attnum=any(c.conkey))",
	} {
		var n int
		check(t, pool.QueryRow(ctx, q).Scan(&n))
		if n != 0 {
			t.Fatal(n, q)
		}
	}
	s := New(pool)
	a, b := player(t, s, false), player(t, s, false)
	g := room(t, s, a, b)
	for _, q := range []string{"update game_steps set kind='changed'", "delete from game_steps", "update players set rating=-1", "insert into receipts(player_id,key,digest) select player_id,key,digest from receipts limit 1"} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Fatal(q)
		}
	}
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	check(t, err)
	defer tx.Rollback(ctx)
	_, err = tx.Exec(ctx, "set local time zone 'Pacific/Auckland'")
	check(t, err)
	var at time.Time
	check(t, tx.QueryRow(ctx, "select started_at from games where id=$1", g.ID).Scan(&at))
	if !at.Add(20 * time.Second).Equal(g.State.Deadline) {
		t.Fatal(at, g.State.Deadline)
	}
}
