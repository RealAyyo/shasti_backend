// Package push delivers pending game invitations to offline devices.
package push

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrRetry = errors.New("temporary notification failure")
	errGone  = errors.New("unregistered device")
)

type retryAfter struct{ delay time.Duration }

func (r *retryAfter) Error() string { return ErrRetry.Error() }

type Message struct {
	Token, InviteID string
	Expires         time.Time
}
type Sender func(Message) error

// Claim one committed job in a single READ COMMITTED statement. Never hold
// locks during provider I/O. Expiry and presence are rechecked on each retry.
func Deliver(ctx context.Context, pool *pgxpool.Pool, send Sender) error {
	var m Message
	var hash []byte
	err := pool.QueryRow(ctx, `with picked as (
 select j.invite_id,j.session_hash,d.token,i.expires_at
 from push_jobs j join invitations i on i.id=j.invite_id
 join push_devices d on d.session_hash=j.session_hash
 join sessions s on s.token_hash=j.session_hash
 left join idle_presence p on p.player_id=s.player_id
 where j.available_at<=now() and i.expires_at>now() and s.expires_at>now()
 and s.player_id in (i.lo,i.hi) and s.player_id<>i.sender
 and (p.until_at is null or p.until_at<=now())
 and not exists(select from seats where player_id in (i.lo,i.hi))
 order by j.available_at limit 1 for update of j skip locked)
 update push_jobs j set available_at=now()+interval '12 seconds' from picked p
 where j.invite_id=p.invite_id and j.session_hash=p.session_hash
 returning p.invite_id,p.session_hash,p.token,p.expires_at`).Scan(&m.InviteID, &hash, &m.Token, &m.Expires)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	delivery := send(m)
	var retry *retryAfter
	if errors.As(delivery, &retry) {
		_, err = pool.Exec(ctx, `update push_jobs set available_at=greatest(available_at,now()+$3::int*interval '1 millisecond') where invite_id=$1 and session_hash=$2`, m.InviteID, hash, max(0, retry.delay.Milliseconds()+1))
		return err
	}
	switch {
	case errors.Is(delivery, ErrRetry):
		return nil
	case errors.Is(delivery, errGone):
		_, err = pool.Exec(ctx, "delete from push_devices where session_hash=$1 and token=$2", hash, m.Token)
		return err
	default:
		_, err = pool.Exec(ctx, "delete from push_jobs where invite_id=$1 and session_hash=$2", m.InviteID, hash)
	}
	return errors.Join(err, delivery)
}

func Run(ctx context.Context, pool *pgxpool.Pool, send Sender) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := Deliver(ctx, pool, send); err != nil && ctx.Err() == nil {
				slog.Warn("push delivery failed", "error", err)
			}
		}
	}
}
