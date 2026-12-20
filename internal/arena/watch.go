package arena

import (
	"context"

	"github.com/jackc/pgx/v5"
)

type Privacy struct {
	Live    string `json:"live"`
	History string `json:"history"`
}

func (s *Service) Privacy(ctx context.Context, a string) (Privacy, error) {
	var p Privacy
	err := s.pool.QueryRow(ctx, "select live,history from privacy where player_id=$1", a).Scan(&p.Live, &p.History)
	if err == pgx.ErrNoRows {
		return Privacy{"friends", "friends"}, nil
	}
	return p, err
}

func (s *Service) SetPrivacy(ctx context.Context, a string, p Privacy) error {
	for _, x := range []string{p.Live, p.History} {
		if x != "friends" && x != "all" && x != "nobody" {
			return ErrInvalid
		}
	}
	_, err := s.pool.Exec(ctx, `insert into privacy values($1,$2,$3)
 on conflict(player_id) do update set live=excluded.live,history=excluded.history`, a, p.Live, p.History)
	return err
}

type Score struct {
	Wins   int `json:"wins"`
	Losses int `json:"losses"`
	Draws  int `json:"draws"`
}

// Stats counts the caller's own head-to-head games, including unrated ones.
func (s *Service) Stats(ctx context.Context, a, b string) (Score, error) {
	if !uuid.MatchString(b) || a == b {
		return Score{}, ErrInvalid
	}
	var score Score
	err := s.pool.QueryRow(ctx, `select count(*) filter(where won),count(*) filter(where not won),count(*) filter(where won is null)
 from (select nullif(position->>'winner','')=case when white_id=$1 then 'white' else 'black' end as won
 from games where status='finished' and ((white_id=$1 and black_id=$2) or (white_id=$2 and black_id=$1))) scores`, a, b).Scan(&score.Wins, &score.Losses, &score.Draws)
	return score, err
}

type WatchSnapshot struct {
	Game    View `json:"game"`
	Viewers int  `json:"viewers"`
}

const countViewers = `select count(*) from spectators v join games g on g.id=v.game_id
 where v.game_id=$1 and g.status='active' and v.expires_at>now()
 and can_view(v.viewer,v.owner_id,case when g.white_id=v.owner_id then g.black_id else g.white_id end,true)`

func (s *Service) Watch(ctx context.Context, viewer, owner string) (WatchSnapshot, error) {
	if !uuid.MatchString(owner) || viewer == owner {
		return WatchSnapshot{}, ErrInvalid
	}
	var result WatchSnapshot
	// READ COMMITTED: the authorization predicate and game snapshot share a
	// statement. A lease is only for counting and never grants read access.
	err := s.write(ctx, func(tx pgx.Tx) error {
		g, err := scanGame(tx.QueryRow(ctx, columns+`join seats focus on focus.game_id=g.id and focus.player_id=$1
 where g.status='active' and $1 in(g.white_id,g.black_id)
 and can_view($2,$1,case when g.white_id=$1 then g.black_id else g.white_id end,true)`, owner, viewer))
		if err != nil {
			return err
		}
		g.Code = ""
		if !g.State.Preparing {
			g.Legal = nil
		}
		result.Game = g
		_, err = tx.Exec(ctx, `insert into spectators values ($1,$2,$3,now()+interval '30 seconds')
 on conflict(viewer) do update set owner_id=excluded.owner_id,game_id=excluded.game_id,expires_at=excluded.expires_at`, viewer, owner, g.ID)
		if err != nil {
			return err
		}
		return tx.QueryRow(ctx, countViewers, g.ID).Scan(&result.Viewers)
	})
	return result, err
}

func (s *Service) StopWatching(ctx context.Context, viewer string) error {
	_, err := s.pool.Exec(ctx, "delete from spectators where viewer=$1", viewer)
	return err
}

func (s *Service) Viewers(ctx context.Context, a, id string) (int, error) {
	if !uuid.MatchString(id) {
		return 0, ErrMissing
	}
	var n int
	err := s.pool.QueryRow(ctx, "select ("+countViewers+") from games where id=$1 and $2 in (white_id,black_id)", id, a).Scan(&n)
	return n, missing(err)
}
