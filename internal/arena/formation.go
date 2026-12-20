package arena

import (
	"context"
	"math/rand/v2"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/jackc/pgx/v5"
)

func (g *View) legal() []game.Move {
	if g.State.Preparing {
		return []game.Move{}
	}
	moves := g.State.Legal()
	// Keep legacy snapshots unchanged outside preparation.
	if len(moves) == 0 {
		return nil
	}
	return moves
}

func (g *View) prepare(ctx context.Context, tx pgx.Tx, blitz bool) (Receipt, error) {
	state := game.NewPreparation(g.now, g.Rated, blitz)
	g.State = &state
	for _, p := range []*Player{&g.White, &g.Black} {
		if p.bot {
			options := [...]string{"classic", "attack", "fortress"}
			return g.choose(ctx, tx, p.ID, options[rand.IntN(len(options))])
		}
	}
	return g.save(ctx, tx, "prepare")
}

// READ COMMITTED: lockGame locks the game first and reloads the seats after
// waiting. The peer may have advanced the version but cannot change our choice.
func (g *View) choose(ctx context.Context, tx pgx.Tx, actor, name string) (Receipt, error) {
	if !g.State.Preparing {
		return Receipt{}, ErrConflict
	}
	if !game.ValidFormation(name) {
		return Receipt{}, ErrInvalid
	}
	p := g.player(actor)
	if p.Ready {
		return Receipt{}, ErrConflict
	}
	p.Ready, p.formation = true, name
	if g.White.Ready && g.Black.Ready {
		return g.open(ctx, tx)
	}
	tag, err := tx.Exec(ctx, "update seats set formation=$3 where game_id=$1 and player_id=$2 and formation is null", g.ID, actor, name)
	if err != nil {
		return Receipt{}, err
	}
	if tag.RowsAffected() != 1 {
		return Receipt{}, ErrConflict
	}
	return g.save(ctx, tx, "formation")
}

// The last choice, clock and first replay frame are committed together.
func (g *View) open(ctx context.Context, tx pgx.Tx) (Receipt, error) {
	if err := g.State.Reveal(g.White.formation, g.Black.formation, g.now); err != nil {
		return Receipt{}, err
	}
	if _, err := tx.Exec(ctx, "update seats set formation=null where game_id=$1 and formation is not null", g.ID); err != nil {
		return Receipt{}, err
	}
	g.White.Ready, g.Black.Ready = false, false
	g.White.formation, g.Black.formation = "", ""
	return g.save(ctx, tx, "start")
}

// A resignation (including account deletion) must not expose a premature
// choice. Use a neutral opening for the replay and settle in this transaction.
func (g *View) resignBeforeStart(ctx context.Context, tx pgx.Tx, actor string) (Receipt, error) {
	if err := g.State.Reveal("", "", g.now); err != nil {
		return Receipt{}, err
	}
	g.White.Ready, g.Black.Ready = false, false
	g.Version++
	if _, err := tx.Exec(ctx, insertStep, g.ID, g.Version, "start", g.now, g.State); err != nil {
		return Receipt{}, err
	}
	if err := g.act(actor, Command{Type: "resign"}); err != nil {
		return Receipt{}, err
	}
	return g.save(ctx, tx, "resign")
}
