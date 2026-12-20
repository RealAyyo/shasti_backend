package arena

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"golang.org/x/sync/errgroup"
)

func enqueue(ctx context.Context, tx pgx.Tx, actor string, rated, blitz, formations bool) error {
	delay := 20_000 + rand.IntN(10_001)
	tag, err := tx.Exec(ctx, `insert into seats(player_id,rated,online_until,bot_after,blitz,formations)
 select id,$2,now()+interval '15 seconds',now()+$3::int*interval '1 millisecond',$4,$5
 from players where id=$1 and (email is not null or not $2)`, actor, rated, delay, blitz, formations)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrGuest
	}
	return err
}

type ticket struct {
	ID           string
	Rating       int
	Rated, Blitz bool
	Since, After time.Time
	Blocked      []string
}

func fits(a, b int, since, now time.Time) bool {
	limit := 100
	switch waited := now.Sub(since); {
	case waited >= 40*time.Second:
		limit = 500
	case waited >= 20*time.Second:
		limit = 250
	}
	return a-b <= limit && b-a <= limit
}

// Always match the earliest compatible pair first. Only unmatched tickets
// are eligible for a fallback. The oldest of the two sets the rating range.
func (s *Service) Pair(ctx context.Context) error {
	rows, err := s.pool.Query(ctx, `select s.player_id,p.rating,s.rated,s.blitz,s.entered_at,s.bot_after,
 array(select target::text from blocks where actor=s.player_id union all select actor::text from blocks where target=s.player_id)
 from seats s join players p on p.id=s.player_id where s.game_id is null and s.online_until>now()
 order by s.entered_at,s.player_id`)
	if err != nil {
		return err
	}
	queue, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ticket])
	if err != nil {
		return err
	}
	now := time.Now()
	var jobs errgroup.Group
	jobs.SetLimit(8)
	for i, a := range queue {
		if a.ID == "" {
			continue
		}
		partner := -1
		for j := i + 1; j < len(queue); j++ {
			b := queue[j]
			if b.ID != "" && a.Rated == b.Rated && a.Blitz == b.Blitz &&
				!slices.Contains(a.Blocked, b.ID) && fits(a.Rating, b.Rating, a.Since, now) {
				partner = j
				break
			}
		}
		var b ticket
		if partner >= 0 {
			b = queue[partner]
			queue[partner].ID = ""
		} else if a.After.After(now) {
			continue
		}
		jobs.Go(func() error {
			err := s.match(ctx, a, b)
			if errors.Is(err, ErrBusy) {
				return nil
			}
			return err
		})
	}
	return jobs.Wait()
}

func (s *Service) match(ctx context.Context, a, b ticket) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		// Lock only the selected queue rows, rechecking cancellations, reconnects
		// and a possible new search by the same player.
		first, second := a, b
		if b.ID != "" && b.ID < a.ID {
			first, second = b, a
		}
		p, err := claim(ctx, tx, first)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var q Player
		if second.ID == "" {
			q, err = findBot(ctx, tx, p.Rating)
		} else {
			if err := allowedPair(ctx, tx, first.ID, second.ID); err != nil {
				if errors.Is(err, ErrMissing) {
					return nil
				}
				return err
			}
			q, err = claim(ctx, tx, second)
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		g := View{White: p, Black: q, now: time.Now().UTC().Truncate(time.Microsecond)}
		err = tx.QueryRow(ctx, `insert into games(status,white_id,black_id,white_rating,black_rating,version)
  values ('waiting',$1,$2,$3,$4,1) returning id`, p.ID, q.ID, p.Rating, q.Rating).Scan(&g.ID)
		if err != nil {
			return err
		}
		if q.bot {
			_, err = tx.Exec(ctx, `insert into seats(player_id,game_id,online_until) values ($1,$2,now()+interval '1 day')`, q.ID, g.ID)
			if err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `update seats set game_id=$3,bot_after=null where player_id in ($1,$2) and game_id is null`, p.ID, q.ID, g.ID)
		if err != nil {
			return err
		}
		_, err = g.start(ctx, tx, a.Rated, a.Blitz)
		return err
	})
}

func claim(ctx context.Context, tx pgx.Tx, t ticket) (Player, error) {
	var p Player
	err := tx.QueryRow(ctx, `select p.id,p.name,p.rating,s.formations from players p join seats s on s.player_id=p.id
 where p.id=$1 and s.entered_at=$2 and s.game_id is null and s.online_until>clock_timestamp() and s.rated=$3 and s.blitz=$4
 for update of s skip locked`, t.ID, t.Since, t.Rated, t.Blitz).Scan(&p.ID, &p.Name, &p.Rating, &p.formations)
	return p, err
}

func findBot(ctx context.Context, tx pgx.Tx, rating int) (Player, error) {
	p := Player{bot: true}
	err := tx.QueryRow(ctx, `select p.id,p.name,p.rating from players p
 where p.is_bot and p.rating between $1::int-100 and $1::int+100
 and not exists(select from seats where player_id=p.id)
 order by abs(p.rating-$1::int),random() limit 1 for update of p skip locked`, rating).Scan(&p.ID, &p.Name, &p.Rating)
	if !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}
	names := []string{"Orion", "Luna", "Nord", "Indigo", "Storm", "Nova", "Sunny", "Vega", "Ice", "Sky", "Kiwi", "Panda", "Cloud", "Jade", "Scout", "Reef", "Atlas", "Red", "Jet", "Lucky", "Mint", "Night"}
	suffix := []string{"Fox", "Step", "One", "Ray", "Stone", "Star", "Bird", "Moon", "King", "Way", "Leaf", "Sun", "Wolf", "Rush", "Rook", "Blue", "Rain", "Wave", "Ace", "Light"}
	for range 5 {
		name := fmt.Sprintf("%s%s%d", names[rand.IntN(len(names))], suffix[rand.IntN(len(suffix))], rand.IntN(10000))
		err = tx.QueryRow(ctx, `insert into players(name,is_bot,rating) values ($1,true,$2) on conflict do nothing returning id,name,rating`, name, max(0, rating+rand.IntN(181)-90)).Scan(&p.ID, &p.Name, &p.Rating)
		if !errors.Is(err, pgx.ErrNoRows) {
			return p, err
		}
	}
	return p, ErrBusy
}
