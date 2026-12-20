package auth

import (
	"context"

	"github.com/jackc/pgx/v5"
)

const reviewAddress = "test@test999.ru"

// This internal identity cannot be entered as a mailbox. A pre-existing
// owner of reviewAddress must never be signed in with the review code.
const reviewIdentity = "review:shasti"

// DisableReview runs before serving requests. READ COMMITTED suffices because
// deleting the challenge first waits for any verifier before revoking sessions.
func (s *Service) DisableReview(ctx context.Context) error {
	s.reviewDisabled = true
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM email_codes WHERE email=$1", reviewIdentity); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "DELETE FROM sessions USING players WHERE player_id=players.id AND players.email=$1", reviewIdentity)
		return err
	})
}
