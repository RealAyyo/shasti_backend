package arena

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/jackc/pgx/v5"
)

func createRoom(ctx context.Context, tx pgx.Tx, actor string) (Receipt, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(100_000_000))
	if err != nil {
		return Receipt{}, err
	}
	r := Receipt{Code: fmt.Sprintf("%08d", n), Version: 1}
	err = tx.QueryRow(ctx, `insert into games(status,code,white_id,white_rating,version)
 select 'waiting',$2,id,rating,1 from players where id=$1 returning id`, actor, r.Code).Scan(&r.GameID)
	if err != nil {
		return Receipt{}, err
	}
	return r, seat(ctx, tx, actor, r.GameID)
}

func seat(ctx context.Context, tx pgx.Tx, id, gameID string) error {
	_, err := tx.Exec(ctx, `insert into seats(player_id,game_id,online_until) values ($1,$2,clock_timestamp()+interval '15 seconds')`, id, gameID)
	return err
}

func (g *View) join(ctx context.Context, tx pgx.Tx, actor string) (Receipt, error) {
	if g.Black.ID != "" || actor == g.White.ID || g.expired() {
		return Receipt{}, ErrConflict
	}
	if err := allowedPair(ctx, tx, actor, g.White.ID); err != nil {
		return Receipt{}, err
	}
	if err := seat(ctx, tx, actor, g.ID); err != nil {
		return Receipt{}, err
	}
	err := tx.QueryRow(ctx, "select id,name,rating,email is null from players where id=$1", actor).Scan(&g.Black.ID, &g.Black.Name, &g.Black.Rating, &g.Black.guest)
	if err != nil {
		return Receipt{}, err
	}
	return g.save(ctx, tx, "join_room")
}

func (g *View) lobby(ctx context.Context, tx pgx.Tx, actor string, c Command) (Receipt, error) {
	switch c.Type {
	case "cancel_room":
		g.Status = "canceled"
	case "ready":
		p := g.player(actor)
		if !p.until.After(g.now) || p.Ready {
			return Receipt{}, ErrConflict
		}
		p.Ready, p.formations = true, c.Formations
		if _, err := tx.Exec(ctx, "update seats set ready=true,formations=$2 where player_id=$1", actor, c.Formations); err != nil {
			return Receipt{}, err
		}
		if g.Black.ID != "" && g.White.Ready && g.Black.Ready && g.White.until.After(g.now) && g.Black.until.After(g.now) {
			// A creator may have taken the seat while an earlier game's result
			// was committing. Snapshot both profiles only after holding both seats.
			err := tx.QueryRow(ctx, `select w.rating,b.rating,w.email is null,b.email is null
			from players w, players b where w.id=$1 and b.id=$2`, g.White.ID, g.Black.ID).
				Scan(&g.White.Rating, &g.Black.Rating, &g.White.guest, &g.Black.guest)
			if err != nil {
				return Receipt{}, err
			}
			return g.start(ctx, tx, !g.White.guest && !g.Black.guest, false)
		}
	default:
		return Receipt{}, ErrInvalid
	}
	return g.save(ctx, tx, c.Type)
}

func (g *View) start(ctx context.Context, tx pgx.Tx, rated, blitz bool) (Receipt, error) {
	if game.RandomColor() == game.Black {
		g.White, g.Black = g.Black, g.White
	}
	if _, err := tx.Exec(ctx, "update seats set ready=false where game_id=$1 and ready", g.ID); err != nil {
		return Receipt{}, err
	}
	g.White.Ready, g.Black.Ready = false, false
	g.Code = ""
	g.Rated = rated
	g.Started = &g.now
	g.Status = "active"
	if (g.White.formations || g.White.bot) && (g.Black.formations || g.Black.bot) {
		return g.prepare(ctx, tx, blitz)
	}
	state := game.NewMatch(g.now, rated, blitz)
	g.State = &state
	return g.save(ctx, tx, "start")
}

// Keep the original wait time on reconnect. A heartbeat after the grace
// period cannot undo a disconnect that a delayed worker hasn't processed yet.
func (s *Service) Presence(ctx context.Context, id string, online bool) error {
	const update = `update seats set
 online_until=case when $2 then statement_timestamp()+interval '15 seconds'
 else least(online_until,statement_timestamp()) end
 where player_id=$1 and online_until>statement_timestamp()-interval '60 seconds'`
	// Most heartbeats only refresh a lease. A lost ready flag must also notify
	// the peer, under the same game -> seats lock order as room commands.
	tag, err := s.pool.Exec(ctx, update+" and (not ready or ($2 and online_until>statement_timestamp()))", id, online)
	if err != nil || tag.RowsAffected() != 0 {
		return err
	}
	var gameID string
	err = s.pool.QueryRow(ctx, "select game_id from seats where player_id=$1 and ready", id).Scan(&gameID)
	if err == pgx.ErrNoRows {
		_, err = s.pool.Exec(ctx, `insert into idle_presence(player_id,until_at)
 select id,now()+case when $2 then interval '15 seconds' else interval '0 seconds' end
 from players where id=$1 and email is not null
 on conflict(player_id) do update set until_at=excluded.until_at`, id, online)
		return err
	}
	if err != nil {
		return err
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		g, err := lockGame(ctx, tx, gameID)
		if err != nil {
			return err
		}
		if g.Status != "waiting" || g.expired() {
			return nil
		}
		p := g.player(id)
		if _, err := tx.Exec(ctx, update, id, online); err != nil {
			return err
		}
		if !p.Ready || online && p.until.After(g.now) {
			return nil
		}
		if _, err := tx.Exec(ctx, "update seats set ready=false where player_id=$1", id); err != nil {
			return err
		}
		p.Ready = false
		_, err = g.save(ctx, tx, "offline")
		return err
	})
}

func (g *View) disconnect() (game.Color, time.Time) {
	color, at := game.White, g.White.until
	if g.Black.ID != "" && g.Black.until.Before(at) {
		color, at = game.Black, g.Black.until
	}
	return color, at.Add(time.Minute)
}

func (g *View) expired() bool {
	_, at := g.disconnect()
	return !g.now.Before(at) || g.State != nil && !g.now.Before(g.State.Deadline)
}
