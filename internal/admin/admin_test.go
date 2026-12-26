package admin

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RealAyyo/shasti_backend/internal/db"
	"github.com/RealAyyo/shasti_backend/internal/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

const secret = "0123456789abcdef0123456789abcdef"

func request(h http.Handler, path, key string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", "/admin/api/"+path, nil)
	r.Header.Set("Authorization", "Bearer "+key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAdminAccess(t *testing.T) {
	for _, c := range []struct {
		config, key string
		want        int
	}{
		{"", "", 404}, {"short", "short", 404}, {secret, "", 401}, {secret, secret + "1", 401}, {secret, "player-token", 401},
		{secret, secret, 400},
	} {
		w := request(Handler(nil, c.config), "summary?days=-1", c.key)
		if w.Code != c.want {
			t.Fatalf("status %d want %d", w.Code, c.want)
		}
	}
}

func read(t *testing.T, h http.Handler, path string, dst any) string {
	t.Helper()
	w := request(h, path, secret)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	if dst != nil {
		if err := json.Unmarshal(w.Body.Bytes(), dst); err != nil {
			t.Fatal(err)
		}
	}
	return w.Body.String()
}

func profiles(t *testing.T, p *pgxpool.Pool) []string {
	t.Helper()
	ids := make([]string, 5)
	for i := range ids {
		if err := p.QueryRow(t.Context(), `insert into players(name,is_bot,email) values ($1,$2,case when $3 then 'hidden@example.org' end) returning id`, fmt.Sprintf("Test%d", i), i == 4, i == 0).Scan(&ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	return ids
}

func TestViewsAndReturnDays(t *testing.T) {
	p := testdb.New(t)
	h := Handler(p, secret)
	paths := []string{"overview", "summary", "live", "retention", "players", "games", "balance", "records", "queue", "reports"}
	for _, path := range paths {
		read(t, h, path, nil)
	}
	ids := profiles(t, p)
	var game string
	err := p.QueryRow(t.Context(), `with starts as (
 select ((now() at time zone 'Europe/Moscow')::date-n) at time zone 'Europe/Moscow' as at
 from unnest(array[32,31,25,2,1,0]) n)
 insert into games(status,white_id,black_id,white_rating,version,position,started_at,finished_at)
 select 'finished',$1,case when at >= ((now() at time zone 'Europe/Moscow')::date-1)::timestamp at time zone 'Europe/Moscow' then $2::uuid else $3::uuid end,1000,1,
 '{"winner":"white","move_number":3,"reason":"resign"}',at,at+interval '2 minutes' from starts returning id`, ids[0], ids[1], ids[4]).Scan(&game)
	if err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`insert into game_steps select id,version,'start',started_at,position from games`,
		`insert into idle_presence select id,now()+interval '1 hour' from players`,
		`insert into seats(player_id,online_until,bot_after) select id,now()-interval '1 second',now() from players where name='Test1'`,
		`insert into player_reports(reporter_id,target_id,target_name,reason) select a.id,b.id,b.name,'spam' from players a,players b where a.name='Test0' and b.name='Test1'`,
	} {
		if _, err = p.Exec(t.Context(), sql); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range append(paths, "player?id="+ids[0], "games?id="+ids[0], "players?q=Test&sort=games", "summary?days=0", "summary?days=1") {
		if strings.Contains(read(t, h, path, nil), "hidden@example.org") {
			t.Fatal("email exposed")
		}
	}
	var live struct{ Online int }
	read(t, h, "live", &live)
	if live.Online != 3 {
		t.Fatal(live)
	}
	var ret struct{ D1, D7, D30, Eligible1, Eligible7, Eligible30 int }
	read(t, h, "retention", &ret)
	if ret.D1 != 1 || ret.D7 != 1 || ret.D30 != 1 || ret.Eligible1 != 1 || ret.Eligible7 != 1 || ret.Eligible30 != 1 {
		t.Fatal(ret)
	}
	var rivals struct{ Human, Repeats int }
	read(t, h, "queue?days=0", &rivals)
	if rivals.Human != 2 || rivals.Repeats != 1 {
		t.Fatal(rivals)
	}
	var botFirst struct{ BotEligible, BotReturned int }
	read(t, h, "retention", &botFirst)
	if botFirst.BotEligible != 1 || botFirst.BotReturned != 1 {
		t.Fatal(botFirst)
	}
	if request(h, "steps?id="+game, secret).Code != 404 {
		t.Fatal("private replay")
	}
	if _, err = p.Exec(t.Context(), `insert into privacy select id,'all','all' from players`); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(read(t, h, "steps?id="+game, nil), "start") {
		t.Fatal("missing replay")
	}
}

type day struct{ Games, Players, New, Returning, Bots, Entries, Seconds int }

func TestDailyModel(t *testing.T) {
	p := testdb.New(t)
	ids := profiles(t, p)
	h := Handler(p, secret)
	rng := rand.New(rand.NewPCG(17, 42))
	counts := map[string]int{}
	var model [7]day
	seen := map[int]bool{}
	for i := range model {
		players := map[int]bool{}
		for range 150 {
			a, b := rng.IntN(4), rng.IntN(5)
			if a == b {
				b = 4
			}
			status := []string{"finished", "active", "waiting", "canceled"}[rng.IntN(4)]
			counts[status]++
			_, err := p.Exec(context.Background(), `insert into games(status,white_id,black_id,white_rating,version,position,started_at,finished_at,next_at)
   select $1,$2,$3,1000,1,case when $1 in ('active','finished') then '{}'::jsonb end,
   case when $1 in ('active','finished') then at end,case when $1='finished' then at+interval '10 seconds' end,
   case when $1='active' then now() end
   from (select ((now() at time zone 'Europe/Moscow')::date-$4::int) at time zone 'Europe/Moscow' at) t`, status, ids[a], ids[b], 6-i)
			if err != nil {
				t.Fatal(err)
			}
			if status == "waiting" || status == "canceled" {
				continue
			}
			d := &model[i]
			d.Games++
			if status == "finished" {
				d.Seconds += 10
			}
			if b == 4 {
				counts["bot"]++
				d.Bots++
			}
			for _, id := range []int{a, b} {
				if id == 4 {
					continue
				}
				d.Entries++
				if players[id] {
					continue
				}
				players[id] = true
				d.Players++
				if seen[id] {
					d.Returning++
				} else {
					d.New++
					seen[id] = true
				}
			}
		}
	}
	var result struct{ Days []day }
	read(t, h, "summary?days=7", &result)
	t.Log(counts)
	if len(result.Days) != 7 {
		t.Fatal(result)
	}
	for i, d := range result.Days {
		if d != model[i] {
			t.Fatalf("seed 17/42 day %d got %+v want %+v", i, d, model[i])
		}
	}
}

func TestOverviewConcurrentStarts(t *testing.T) {
	p := testdb.New(t)
	ids := profiles(t, p)
	h := Handler(p, secret)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		for range 100 {
			if ctx.Err() != nil {
				break
			}
			_, err := p.Exec(t.Context(), `insert into games(status,white_id,black_id,white_rating,version,position,started_at,next_at)
   values ('active',$1,$2,1000,1,'{}',now(),now())`, ids[0], ids[4])
			if err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	for range 15 {
		var summary struct{ Totals struct{ Today day } }
		var live struct{ Active int }
		result := []any{&summary, &live}
		read(t, h, "overview", &result)
		d := summary.Totals.Today
		if live.Active != d.Games || d.Games != d.Entries || d.Games != d.Bots {
			t.Fatal(live, d)
		}
	}
}

func TestAdminLimitAndReadFailure(t *testing.T) {
	p := testdb.New(t)
	h := Handler(p, secret)
	for range 10 {
		if request(h, "summary", "bad").Code != 401 {
			t.Fatal("expected 401")
		}
	}
	if request(h, "summary", "bad").Code != 429 {
		t.Fatal("unlimited guesses")
	}
	if _, err := p.Exec(t.Context(), "alter table games rename to unavailable"); err != nil {
		t.Fatal(err)
	}
	w := request(h, "summary", secret)
	if w.Code != 503 || w.Body.Len() != 0 {
		t.Fatal("database error exposed")
	}
}

func TestExistingHistoryAndTimeZone(t *testing.T) {
	p := testdb.New(t)
	ids := profiles(t, p)
	_, err := p.Exec(t.Context(), `insert into games(status,white_id,black_id,white_rating,version,position,started_at,finished_at)
 values ('finished',$1,$2,1000,1,'{}','2026-01-01 21:00:00+00','2026-01-01 21:02:00+00')`, ids[0], ids[4])
	if err != nil {
		t.Fatal(err)
	}
	// Reproduce the previous schema in this test's private namespace.
	_, err = p.Exec(t.Context(), "drop table online_samples,search_outcomes;delete from schema_versions where version=8")
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Migrate(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	for _, zone := range []string{"UTC", "Asia/Tokyo", "America/New_York"} {
		config := p.Config().Copy()
		config.ConnConfig.RuntimeParams["timezone"] = zone
		other, err := pgxpool.NewWithConfig(t.Context(), config)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(other.Close)
		var records struct {
			Daily struct {
				Day string
				N   int
			}
		}
		read(t, Handler(other, secret), "records", &records)
		if records.Daily.Day != "2026-01-02" || records.Daily.N != 1 {
			t.Fatal(zone, records)
		}
	}
}
