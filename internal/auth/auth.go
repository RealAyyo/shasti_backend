// Package auth issues opaque sessions to guests and to players verified by email.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/limit"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var Schema string

var (
	ErrNameRequired = errors.New("name_required")
	ErrUnauthorized = errors.New("invalid or expired credentials")
	errRateLimited  = errors.New("too many attempts")
	errDelivery     = errors.New("email delivery failed")
)

type Mailer interface {
	SendCode(ctx context.Context, email, code string) error
}

type Service struct {
	pool           *pgxpool.Pool
	mailer         Mailer
	limits         limit.Window
	reviewDisabled bool
}

func New(pool *pgxpool.Pool, mailer Mailer) *Service {
	return &Service{pool: pool, mailer: mailer}
}

type profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Rating int    `json:"rating"`
	Wins   int    `json:"wins"`
	Losses int    `json:"losses"`
}

type player struct {
	profile
	Guest     bool `json:"guest"`
	NeedsName bool `json:"needs_name"`
}

type session struct {
	Token     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
	Player    player    `json:"player"`
}

type challenge struct {
	Challenge  string    `json:"challenge"`
	CodeLength int       `json:"code_length,omitempty"`
	ExpiresAt  time.Time `json:"expires_at"`
}

func secret() string {
	var b [32]byte
	rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

func digest(data string) []byte {
	hash := sha256.Sum256([]byte(data))
	return hash[:]
}

// BearerHash extracts a credential for operations that check the session
// inside their own transaction. A valid encoding alone grants no access.
func BearerHash(r *http.Request) ([]byte, error) {
	scheme, value, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || len(value) != 43 {
		return nil, ErrUnauthorized
	}
	return digest(value), nil
}

func (s *Service) Authenticate(r *http.Request) (string, error) {
	return s.authenticate(r, false)
}

func (s *Service) authenticate(r *http.Request, allowIncomplete bool) (string, error) {
	hash, err := BearerHash(r)
	if err != nil {
		return "", err
	}
	var id string
	var needsName bool
	err = s.pool.QueryRow(r.Context(), `
		SELECT p.id,p.needs_name FROM sessions s JOIN players p ON p.id=s.player_id
		WHERE s.token_hash=$1 AND s.expires_at>statement_timestamp() AND NOT p.is_bot`, hash).Scan(&id, &needsName)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrUnauthorized
	}
	if err == nil && needsName && !allowIncomplete {
		return "", ErrNameRequired
	}
	return id, err
}

func (s *Service) requestCode(ctx context.Context, email string) (challenge, error) {
	if email == reviewAddress {
		if s.reviewDisabled {
			return challenge{}, ErrUnauthorized
		}
		return s.storeCode(ctx, reviewIdentity, "0000")
	}
	if s.mailer == nil {
		return challenge{}, errDelivery
	}
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return challenge{}, err
	}
	code := fmt.Sprintf("%06d", n)
	return s.storeCode(ctx, email, code)
}

func (s *Service) storeCode(ctx context.Context, email, code string) (challenge, error) {
	ticket := challenge{Challenge: secret()}
	// Keep the high-entropy secret with the client. A database dump alone
	// cannot be used to enumerate the six-digit codes.
	key := digest(ticket.Challenge)
	err := s.pool.QueryRow(ctx, `
		INSERT INTO email_codes (email,challenge_hash,code_hash,expires_at)
		VALUES ($1,$2,$3,now()+interval '10 minutes')
		ON CONFLICT (email) DO UPDATE SET
			challenge_hash=excluded.challenge_hash, code_hash=excluded.code_hash,
			attempts_left=excluded.attempts_left, sent_at=excluded.sent_at, expires_at=excluded.expires_at
		WHERE email_codes.sent_at <= now()-interval '1 minute'
		RETURNING expires_at`, email, key, digest(ticket.Challenge+code)).Scan(&ticket.ExpiresAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return challenge{}, errRateLimited
	}
	if err != nil {
		return challenge{}, err
	}

	if email == reviewIdentity {
		ticket.CodeLength = len(code)
		return ticket, nil
	}
	// Do not hold a database connection while contacting SMTP.
	if err := s.mailer.SendCode(ctx, email, code); err != nil {
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_, _ = s.pool.Exec(cleanup, "DELETE FROM email_codes WHERE challenge_hash=$1", key)
		return challenge{}, errDelivery
	}
	return ticket, nil
}

func (s *Service) guest(ctx context.Context) (session, error) {
	var issued session
	// READ COMMITTED suffices because the new player and session are unpublished
	// until the same commit, and unique constraints arbitrate collisions.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		p, err := scanPlayer(tx.QueryRow(ctx, `
			INSERT INTO players (name) VALUES ($1) RETURNING `+playerFields, "Guest_"+rand.Text()[:12]))
		if err != nil {
			return err
		}
		issued, err = issue(ctx, tx, p)
		return err
	})
	return issued, err
}

type verification struct {
	Challenge string `json:"challenge"`
	Code      string `json:"code"`
	Name      string `json:"name"`
}

func (s *Service) verify(ctx context.Context, v verification, guestHash []byte) (session, error) {
	var issued session
	// READ COMMITTED rechecks the UPDATE predicate after waiting for another
	// verifier. Only the first success can consume a code and rotate a session.
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
		var email string
		var valid bool
		err := tx.QueryRow(ctx, `
			UPDATE email_codes
			SET attempts_left = CASE WHEN code_hash=$2 THEN 0 ELSE attempts_left-1 END
			WHERE challenge_hash=$1 AND attempts_left>0 AND expires_at>clock_timestamp()
			RETURNING email, code_hash=$2`, digest(v.Challenge), digest(v.Challenge+v.Code)).Scan(&email, &valid)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		if !valid {
			return nil
		} // Commit the failed attempt.

		if email == reviewIdentity {
			if s.reviewDisabled {
				return ErrUnauthorized
			}
			guestHash = nil
			v.Name = "Review_" + rand.Text()[:10]
		}
		p, err := account(ctx, tx, email, v.Name, guestHash)
		if err != nil {
			return err
		}
		issued, err = issue(ctx, tx, p)
		return err
	})
	if err == nil && issued.Token == "" {
		err = ErrUnauthorized
	}
	return issued, err
}

func account(ctx context.Context, tx pgx.Tx, email, name string, guestHash []byte) (player, error) {
	p, err := scanPlayer(tx.QueryRow(ctx, "SELECT "+playerFields+" FROM players WHERE email=$1", email))
	if !errors.Is(err, pgx.ErrNoRows) {
		return p, err
	}

	needsName := name == ""
	if guestHash == nil {
		if name == "" {
			name = "Player_" + rand.Text()[:12]
		}
		return scanPlayer(tx.QueryRow(ctx, `
			INSERT INTO players (email,name,needs_name) VALUES ($1,$2,$3) RETURNING `+playerFields, email, name, needsName))
	}

	p, err = scanPlayer(tx.QueryRow(ctx, `
		WITH old AS (
			DELETE FROM sessions WHERE token_hash=$1 AND expires_at>clock_timestamp()
			RETURNING player_id
		)
		UPDATE players SET email=$2,name=coalesce(nullif($3,''),name),needs_name=$4
		WHERE id IN (SELECT player_id FROM old) AND email IS NULL AND NOT is_bot
		RETURNING `+playerFields, guestHash, email, name, needsName))
	if errors.Is(err, pgx.ErrNoRows) {
		return player{}, ErrUnauthorized
	}
	return p, err
}

func issue(ctx context.Context, tx pgx.Tx, p player) (session, error) {
	value := session{Token: secret(), Player: p}
	err := tx.QueryRow(ctx, `
		INSERT INTO sessions(token_hash,player_id,expires_at)
		VALUES ($1,$2,now()+interval '30 days') RETURNING expires_at`, digest(value.Token), p.ID).Scan(&value.ExpiresAt)
	return value, err
}

const playerFields = "id,name,rating,wins,losses,email IS NULL,needs_name"

func scanPlayer(row pgx.Row) (player, error) {
	var p player
	err := row.Scan(&p.ID, &p.Name, &p.Rating, &p.Wins, &p.Losses, &p.Guest, &p.NeedsName)
	return p, err
}
