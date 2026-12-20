package arena

import (
	"context"

	"github.com/jackc/pgx/v5"
)

// A wire-only marker, never a row in players. No ID can link the erased
// player's archived matches to each other or to a later registration.
func deletedPlayer() Player {
	return Player{ID: "00000000-0000-0000-0000-000000000000", Name: "Deleted player", Deleted: true}
}

// DeleteAccount uses write's READ COMMITTED transaction and deadlock retries.
// Locking the identity blocks new FK references. Recheck the bearer under
// lock so concurrent logout, guest upgrade or a second deletion cannot win twice.
func (s *Service) DeleteAccount(ctx context.Context, sessionHash []byte) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		var id string
		var email *string
		err := tx.QueryRow(ctx, `select p.id,p.email from players p
 join sessions s on s.player_id=p.id
 where s.token_hash=$1 and s.expires_at>clock_timestamp() and not p.is_bot
 for update of p,s`, sessionHash).Scan(&id, &email)
		if err != nil {
			return missing(err)
		}
		if err = leaveBeforeDeletion(ctx, tx, id); err != nil {
			return err
		}

		// game_steps contains board positions only. Keep the immutable replay
		// and opponent's exact result while unlinking the account from games.
		var b pgx.Batch
		b.Queue("delete from email_codes where email=$1", email)
		b.Queue("delete from receipts where player_id=$1", id)
		b.Queue("delete from privacy where player_id=$1", id)
		b.Queue("delete from idle_presence where player_id=$1", id)
		b.Queue("delete from spectators where viewer=$1 or owner_id=$1", id)
		b.Queue("delete from friendships where lo=$1 or hi=$1", id)
		b.Queue("delete from blocks where actor=$1 or target=$1", id)
		b.Queue("update games set white_id=null,white_rating=0,white_delta=0 where white_id=$1", id)
		b.Queue("update games set black_id=null,black_rating=0,black_delta=0 where black_id=$1", id)
		// The opponent must still receive the final state, without the old
		// name or ID. Drop personal, social and emotion events for this user.
		b.Queue(`delete from outbox where player_id=$1 or payload->>'player_id'=$1::uuid::text`, id)
		b.Queue(`update outbox set payload=jsonb_set(payload,'{game,white}',$2::jsonb)
 where payload#>>'{game,white,id}'=$1`, id, deletedPlayer())
		b.Queue(`update outbox set payload=jsonb_set(payload,'{game,black}',$2::jsonb)
 where payload#>>'{game,black,id}'=$1`, id, deletedPlayer())
		// Cascades clear reports, sessions, device tokens and pending pushes.
		b.Queue("delete from players where id=$1", id)
		return tx.SendBatch(ctx, &b).Close()
	})
}

func leaveBeforeDeletion(ctx context.Context, tx pgx.Tx, id string) error {
	// Matchmaking may have already claimed this seat. After waiting for its
	// transaction, the next statement sees the newly started game.
	if _, err := tx.Exec(ctx, "delete from seats where player_id=$1 and game_id is null", id); err != nil {
		return err
	}
	var gameID string
	err := tx.QueryRow(ctx, "select game_id from seats where player_id=$1", id).Scan(&gameID)
	if err == pgx.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	g, err := lockGame(ctx, tx, gameID)
	if err != nil {
		return err
	}
	switch g.Status {
	case "waiting":
		_, err = g.lobby(ctx, tx, id, Command{Type: "cancel_room"})
	case "active":
		if g.State.Preparing {
			_, err = g.resignBeforeStart(ctx, tx, id)
			return err
		}
		if err = g.act(id, Command{Type: "resign"}); err == nil {
			_, err = g.save(ctx, tx, "resign")
		}
	}
	return err
}
