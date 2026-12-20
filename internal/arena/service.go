// Package arena coordinates matchmaking, timed games and durable notifications.
package arena

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrBusy     = errors.New("already_busy")
	ErrInvalid  = errors.New("invalid_action")
	ErrConflict = errors.New("state_changed")
	ErrMissing  = errors.New("not_found")
	ErrLimited  = errors.New("rate_limited")
	ErrGuest    = errors.New("registration_required")
	uuid        = regexp.MustCompile("^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$")
	commandKey  = regexp.MustCompile("^[a-zA-Z0-9_-]{16,64}$")
	roomCode    = regexp.MustCompile("^[0-9]{8}$")
)

type Service struct{ pool *pgxpool.Pool }

func New(pool *pgxpool.Pool) *Service { return &Service{pool: pool} }

// Zero means the field was omitted. Explicit zero and null are invalid.
type TurnLimit int

func (v *TurnLimit) UnmarshalJSON(raw []byte) error {
	switch string(raw) {
	case "10":
		*v = 10
	case "20":
		*v = 20
	default:
		return ErrInvalid
	}
	return nil
}

func (v TurnLimit) seconds() int {
	if v == 10 {
		return 10
	}
	return 20
}

type Command struct {
	TurnSeconds TurnLimit `json:"turn_seconds,omitempty"`
	Formations  bool      `json:"formations,omitempty"`
	Formation   string    `json:"formation,omitempty"`
	PlayerID    string    `json:"player_id,omitempty"`
	InviteID    string    `json:"invite_id,omitempty"`
	ID          string    `json:"id"`
	Type        string    `json:"type"`
	GameID      string    `json:"game_id,omitempty"`
	Version     int       `json:"version,omitempty"`
	Rated       bool      `json:"rated,omitempty"`
	Blitz       bool      `json:"blitz,omitempty"`
	Code        string    `json:"code,omitempty"`
	From        string    `json:"from,omitempty"`
	To          string    `json:"to,omitempty"`
	Emotion     string    `json:"emotion,omitempty"`
}

type Receipt struct {
	InviteID string `json:"invite_id,omitempty"`
	GameID   string `json:"game_id,omitempty"`
	Version  int    `json:"version,omitempty"`
	Code     string `json:"code,omitempty"`
}

// READ COMMITTED: commands serialize on the game, then its seats in UUID order.
// Uniqueness of seats and receipts also resolves races when no row exists yet.
func (s *Service) write(ctx context.Context, fn func(pgx.Tx) error) error {
	for attempt := 0; ; attempt++ {
		err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, fn)
		var pe *pgconn.PgError
		if !errors.As(err, &pe) {
			return err
		}
		if pe.Code == "23505" && pe.ConstraintName == "seats_pkey" {
			return ErrBusy
		}
		retry := pe.Code == "40P01" || pe.Code == "40001" || pe.Code == "23505" && pe.ConstraintName == "room_codes"
		if attempt >= 3 || !retry {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Millisecond << attempt):
		}
	}
}

func (s *Service) Do(ctx context.Context, actor string, c Command) (Receipt, error) {
	if !commandKey.MatchString(c.ID) {
		return Receipt{}, ErrInvalid
	}
	body, err := json.Marshal(c)
	if err != nil {
		return Receipt{}, err
	}
	hash := sha256.Sum256(body)
	var result Receipt
	err = s.write(ctx, func(tx pgx.Tx) error {
		result = Receipt{}
		tag, err := tx.Exec(ctx, "insert into receipts(player_id,key,digest) values ($1,$2,$3) on conflict do nothing", actor, c.ID, hash[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var prior []byte
			err := tx.QueryRow(ctx, "select digest,response from receipts where player_id=$1 and key=$2", actor, c.ID).Scan(&prior, &result)
			if err != nil {
				return err
			}
			if !bytes.Equal(prior, hash[:]) {
				return ErrConflict
			}
			return nil
		}
		result, err = execute(ctx, tx, actor, c)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "update receipts set response=$3 where player_id=$1 and key=$2", actor, c.ID, result)
		return err
	})
	return result, err
}

func execute(ctx context.Context, tx pgx.Tx, actor string, c Command) (Receipt, error) {
	if c.Formations && c.Type != "queue" && c.Type != "ready" || c.Formation != "" && c.Type != "formation" {
		return Receipt{}, ErrInvalid
	}
	// Keep blitz in the command digest so old receipts remain replayable.
	if c.Blitz {
		return Receipt{}, ErrInvalid
	}
	if c.TurnSeconds != 0 && c.Type != "invite" && c.Type != "create_room" {
		return Receipt{}, ErrInvalid
	}
	if c.TurnSeconds != 0 && c.TurnSeconds != 10 && c.TurnSeconds != 20 {
		return Receipt{}, ErrInvalid
	}
	if c.Social() {
		return socialCommand(ctx, tx, actor, c)
	}
	if c.PlayerID != "" || c.InviteID != "" {
		return Receipt{}, ErrInvalid
	}
	switch c.Type {
	case "queue":
		return Receipt{}, enqueue(ctx, tx, actor, c.Rated, c.Formations)
	case "cancel_queue":
		tag, err := tx.Exec(ctx, "delete from seats where game_id is null and player_id=$1", actor)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrConflict
		}
		return Receipt{}, err
	case "create_room":
		return createRoom(ctx, tx, actor, c.TurnSeconds.seconds())
	case "join_room":
		if !roomCode.MatchString(c.Code) {
			return Receipt{}, ErrInvalid
		}
		err := tx.QueryRow(ctx, "select id from games where code=$1 and status='waiting' for update", c.Code).Scan(&c.GameID)
		if err != nil {
			return Receipt{}, missing(err)
		}
	}
	if !uuid.MatchString(c.GameID) {
		return Receipt{}, ErrInvalid
	}
	g, err := lockGame(ctx, tx, c.GameID)
	if err != nil {
		return Receipt{}, err
	}
	if c.Type == "join_room" {
		return g.join(ctx, tx, actor)
	}
	if !g.includes(actor) {
		return Receipt{}, ErrMissing
	}
	if g.Status == "finished" || g.Status == "canceled" {
		return Receipt{}, ErrConflict
	}
	if g.expired() {
		return Receipt{}, ErrConflict
	}
	if g.Status == "waiting" {
		return g.lobby(ctx, tx, actor, c)
	}
	if c.Type == "formation" {
		return g.choose(ctx, tx, actor, c.Formation)
	}
	if c.Type == "emotion" {
		return g.emote(ctx, tx, actor, c)
	}
	if c.Version != g.Version {
		return Receipt{}, ErrConflict
	}
	if g.State.Preparing {
		if c.Type != "resign" {
			return Receipt{}, ErrConflict
		}
		return g.resignBeforeStart(ctx, tx, actor)
	}
	if err := g.act(actor, c); err != nil {
		return Receipt{}, err
	}
	return g.save(ctx, tx, c.Type)
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrMissing
	}
	return err
}
