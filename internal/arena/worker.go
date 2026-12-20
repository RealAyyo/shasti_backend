package arena

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/realtime"
	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func (g *View) publish(batch *pgx.Batch, data any) {
	ids := make([]string, 0, 2)
	for _, p := range []Player{g.White, g.Black} {
		if !p.bot && p.ID != "" {
			ids = append(ids, p.ID)
		}
	}
	batch.Queue("insert into outbox(player_id,payload) select unnest($1::uuid[]),$2", ids, data)
}

type Publisher interface {
	Publish(context.Context, []realtime.Event) error
}

const batchSize = 128

// Flush claims a short lease in a single statement. Network I/O never holds
// a transaction open. Consumers discard duplicates by game version or action ID.
func (s *Service) Flush(ctx context.Context, p Publisher) (int, error) {
	rows, err := s.pool.Query(ctx, `with picked as (
 select id from outbox where available_at<=now() order by available_at,id limit $1 for update skip locked
 ), claimed as (
 update outbox o set available_at=now()+interval '5 seconds' from picked
 where o.id=picked.id returning o.id,o.player_id,o.payload,coalesce(o.watch_id::text,'')
 ) select * from claimed order by id`, batchSize)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []int64
	var events []realtime.Event
	for rows.Next() {
		var id int64
		var e realtime.Event
		if err := rows.Scan(&id, &e.PlayerID, &e.Data, &e.WatchID); err != nil {
			return 0, err
		}
		ids = append(ids, id)
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if len(ids) == 0 {
		return 0, nil
	}
	if err = p.Publish(ctx, events); err != nil {
		return 0, err
	}
	_, err = s.pool.Exec(ctx, "delete from outbox where id=any($1::bigint[])", ids)
	return len(ids), err
}

func (s *Service) due(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, "delete from seats where game_id is null and online_until<=now()-interval '60 seconds'")
	if err != nil {
		return err
	}
	rows, err := s.pool.Query(ctx, `select id from games where status='active' and next_at<=now()
 union select game_id from seats where game_id is not null and
 (online_until<=now()-interval '60 seconds' or ready and online_until<=now()) limit 256`)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	var jobs errgroup.Group
	jobs.SetLimit(8)
	for _, id := range ids {
		jobs.Go(func() error { return s.Tick(ctx, id) })
	}
	return jobs.Wait()
}

func (s *Service) cleanup(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `delete from idle_presence where until_at<now(); delete from sessions where expires_at<now();
 delete from email_codes where expires_at<now();
 delete from player_reports where created_at<now()-interval '90 days';
 delete from receipts where created_at<now()-interval '7 days'`)
	return err
}

func (s *Service) Run(ctx context.Context, p Publisher) {
	var wg sync.WaitGroup
	loop := func(name string, period time.Duration, run func(context.Context) error) {
		wg.Go(func() {
			ticker := time.NewTicker(period)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if err := run(ctx); err != nil && ctx.Err() == nil {
						slog.Error("background job", "job", name, "error", err)
					}
				}
			}
		})
	}
	loop("timers", 200*time.Millisecond, s.due)
	loop("queue", 250*time.Millisecond, s.Pair)
	loop("cleanup", time.Hour, s.cleanup)
	loop("social expiry", time.Minute, func(ctx context.Context) error {
		_, err := s.pool.Exec(ctx, `delete from spectators where expires_at<now();delete from invitations where expires_at<now()`)
		return err
	})
	for range 2 {
		loop("publish", 30*time.Millisecond, func(ctx context.Context) error {
			for {
				n, err := s.Flush(ctx, p)
				if n < batchSize || err != nil {
					return err
				}
			}
		})
	}
	wg.Wait()
}
