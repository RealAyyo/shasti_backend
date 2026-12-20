package arena

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/jackc/pgx/v5"
)

func (g *View) act(actor string, c Command) error {
	if c.Type == "resign" {
		loser := game.White
		if actor == g.Black.ID {
			loser = game.Black
		}
		g.State.Lose(loser, "resign")
		return nil
	}
	if actor != g.turn().ID {
		return ErrConflict
	}
	switch c.Type {
	case "roll":
		if g.State.Roll(game.RollDice(), g.now) != nil {
			return ErrConflict
		}
	case "move":
		if g.State.Play(game.Move{From: c.From, To: c.To}, g.now) != nil {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}
	return nil
}

func (g *View) emote(ctx context.Context, tx pgx.Tx, actor string, c Command) (Receipt, error) {
	switch c.Emotion {
	case "smile", "wave", "wow", "laugh", "heart", "think", "clap", "gg":
	default:
		return Receipt{}, ErrInvalid
	}
	tag, err := tx.Exec(ctx, `update seats set last_emotion=$2 where player_id=$1 and
 (last_emotion is null or last_emotion <= $2::timestamptz-interval '2 seconds')`, actor, g.now)
	if err != nil {
		return Receipt{}, err
	}
	if tag.RowsAffected() != 1 {
		return Receipt{}, ErrLimited
	}
	event := map[string]any{"type": "emotion", "id": c.ID, "game_id": g.ID, "player_id": actor, "emotion": c.Emotion, "at": g.now}
	var batch pgx.Batch
	g.publish(&batch, event)
	return g.receipt(), tx.SendBatch(ctx, &batch).Close()
}

func (g *View) receipt() Receipt { return Receipt{GameID: g.ID, Code: g.Code, Version: g.Version} }

const insertStep = `insert into game_steps(game_id,version,kind,at,position)
  values($1,$2,$3,$4,$5)`

func (g *View) save(ctx context.Context, tx pgx.Tx, kind string) (Receipt, error) {
	// All writes for a transition travel in a single database round trip.
	var batch pgx.Batch
	g.Version++
	if g.State != nil {
		g.Legal = g.legal()
	}
	if g.State != nil && !g.State.Preparing {
		if g.State.Reason != "" {
			g.Status = "finished"
			g.Finished = &g.now
			g.score(&batch)
		}
		batch.Queue(insertStep, g.ID, g.Version, kind, g.now, g.State)
	}
	g.schedule()
	batch.Queue(`update games set status=$2,version=$3,code=nullif($4,''),
 white_id=$5,black_id=nullif($6,'')::uuid,white_rating=$7,black_rating=$8,
 white_delta=$9,black_delta=$10,rated=$11,position=$12,
 next_at=$13,started_at=$14,finished_at=$15 where id=$1`,
		g.ID, g.Status, g.Version, g.Code, g.White.ID, g.Black.ID, g.White.Rating, g.Black.Rating,
		g.White.Delta, g.Black.Delta, g.Rated, g.State, g.next, g.Started, g.Finished)
	if g.Status == "canceled" || g.Status == "finished" {
		batch.Queue("delete from seats where game_id=$1", g.ID)
	}
	if g.State != nil {
		batch.Queue(`insert into outbox(player_id,watch_id,payload)
 select $1,$2,'{"type":"watch"}'::jsonb where exists
 (select from spectators where game_id=$2 and expires_at>now())`, g.White.ID, g.ID)
	}
	g.publish(&batch, map[string]any{"type": "game", "game": g})
	return g.receipt(), tx.SendBatch(ctx, &batch).Close()
}

func (g *View) score(batch *pgx.Batch) {
	if !g.Rated || g.State.Winner == "" {
		return
	}
	whiteWon := g.State.Winner == game.White
	g.White.Delta = game.RatingDelta(g.White.Rating, g.Black.Rating, whiteWon)
	g.Black.Delta = game.RatingDelta(g.Black.Rating, g.White.Rating, !whiteWon)
	batch.Queue(`update players set
 rating=rating+case when id=$1 then $3::int else $4::int end,
 wins=wins+(id=$5)::int,losses=losses+(id<>$5)::int
 where id in ($1,$2)`, g.White.ID, g.Black.ID, g.White.Delta, g.Black.Delta, g.winner())
}

func (g *View) winner() string {
	if g.State.Winner == game.White {
		return g.White.ID
	}
	return g.Black.ID
}

func (g *View) schedule() {
	g.next = nil
	if g.Status != "active" {
		return
	}
	at := g.State.Deadline
	if !g.State.Preparing && g.turn().bot {
		delay := 700 + rand.IntN(1700)
		if g.State.Dice != [2]int{} && g.State.ForcedFrom == "" {
			delay += 600 + rand.IntN(2700)
		}
		if t := g.now.Add(time.Duration(delay) * time.Millisecond); t.Before(at) {
			at = t
		}
	}
	g.next = &at
}

// Tick rechecks both clocks under the same lock as player commands.
func (s *Service) Tick(ctx context.Context, id string) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		g, err := lockGame(ctx, tx, id)
		if err != nil {
			return err
		}
		if g.Status == "finished" || g.Status == "canceled" {
			return nil
		}
		loser, at := g.disconnect()
		switch {
		case g.State != nil && g.State.Preparing:
			if !g.now.Before(g.State.Deadline) {
				_, err = g.open(ctx, tx)
			}
		case !at.After(g.now) && (g.State == nil || !g.State.Deadline.Before(at)):
			if g.State == nil {
				g.Status = "canceled"
			} else {
				g.State.Lose(loser, "disconnect")
			}
			_, err = g.save(ctx, tx, "disconnect")
		case g.Status == "waiting":
			if (g.White.Ready && !g.White.until.After(g.now)) || (g.Black.Ready && !g.Black.until.After(g.now)) {
				_, err = tx.Exec(ctx, "update seats set ready=false where game_id=$1 and online_until<=$2", g.ID, g.now)
				if err != nil {
					return err
				}
				g.White.Ready = g.White.Ready && g.White.until.After(g.now)
				g.Black.Ready = g.Black.Ready && g.Black.until.After(g.now)
				_, err = g.save(ctx, tx, "offline")
			}
		case !g.now.Before(g.State.Deadline):
			if err = g.State.Timeout(g.now); err != nil {
				return err
			}
			_, err = g.save(ctx, tx, "timeout")
		case g.turn().bot && !g.next.After(g.now):
			action := Command{Type: "roll"}
			if g.State.Dice != [2]int{} {
				level := min(3, max(1, 2+(g.turn().Rating-1000)/150))
				move := game.BotMove(*g.State, level)
				action = Command{Type: "move", From: move.From, To: move.To}
			}
			if err = g.act(g.turn().ID, action); err != nil {
				return err
			}
			_, err = g.save(ctx, tx, action.Type)
		}
		return err
	})
}
