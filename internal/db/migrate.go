package db

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"

	"github.com/RealAyyo/shasti_backend/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed games.sql
var games string

//go:embed social.sql
var social string

func Migrate(ctx context.Context, pool *pgxpool.Pool) error {
	// READ COMMITTED refreshes the ledger after the transaction-scoped migration lock.
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "set local lock_timeout='3s'; set local statement_timeout='30s'"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(71777,hashtext(current_schema()))"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "create table if not exists schema_versions(version int primary key, digest bytea not null)"); err != nil {
			return err
		}
		for i, sql := range []string{auth.Schema, games, social} {
			digest := sha256.Sum256([]byte(sql))
			var same bool
			err := tx.QueryRow(ctx, "select digest=$2 from schema_versions where version=$1", i+1, digest[:]).Scan(&same)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				if _, err := tx.Exec(ctx, sql); err != nil {
					return fmt.Errorf("migration %d: %w", i+1, err)
				}
				if _, err := tx.Exec(ctx, "insert into schema_versions values ($1,$2)", i+1, digest[:]); err != nil {
					return err
				}
			case err != nil:
				return err
			case !same:
				return fmt.Errorf("migration %d has changed since application", i+1)
			}
		}
		return nil
	})
}
