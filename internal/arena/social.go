package arena

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

func (c Command) Social() bool {
	switch c.Type {
	case "friend_request", "friend_accept", "friend_decline", "friend_cancel", "friend_remove", "block", "unblock", "invite", "rematch", "accept_invite", "decline_invite", "cancel_invite":
		return true
	}
	return false
}

// READ COMMITTED: serialize even absent edges. A subsequent statement sees
// the previous holder's committed blocks, friendship and pending invitation.
func lockPair(ctx context.Context, tx pgx.Tx, a, b string) error {
	_, err := tx.Exec(ctx, "select pg_advisory_xact_lock(71778,hashtext($1))", min(a, b)+max(a, b))
	return err
}

func allowedPair(ctx context.Context, tx pgx.Tx, a, b string) error {
	if err := lockPair(ctx, tx, a, b); err != nil {
		return err
	}
	var blocked bool
	if err := tx.QueryRow(ctx, "select is_blocked($1,$2)", a, b).Scan(&blocked); err != nil {
		return err
	}
	if blocked {
		return ErrMissing
	}
	return nil
}

func socialCommand(ctx context.Context, tx pgx.Tx, a string, c Command) (Receipt, error) {
	b := c.PlayerID
	if !uuid.MatchString(b) || a == b {
		return Receipt{}, ErrInvalid
	}
	lo, hi := min(a, b), max(a, b)
	if err := lockPair(ctx, tx, a, b); err != nil {
		return Receipt{}, err
	}
	var account, target, blocked bool
	err := tx.QueryRow(ctx, `select exists(select from players where id=$1 and email is not null and not needs_name),
 exists(select from players where id=$2 and email is not null and not needs_name),is_blocked($1,$2)`, a, b).Scan(&account, &target, &blocked)
	if err != nil {
		return Receipt{}, err
	}
	if !account {
		return Receipt{}, ErrGuest
	}
	if !target {
		return Receipt{}, ErrMissing
	}
	if c.Type == "block" || c.Type == "unblock" {
		notifyPeer := false
		if c.Type == "block" {
			tag, deleteErr := tx.Exec(ctx, "delete from friendships where lo=$1 and hi=$2", lo, hi)
			notifyPeer = tag.RowsAffected() > 0
			if deleteErr != nil {
				return Receipt{}, deleteErr
			}
			_, err = tx.Exec(ctx, "insert into blocks values ($1,$2) on conflict do nothing", a, b)
		} else {
			_, err = tx.Exec(ctx, "delete from blocks where actor=$1 and target=$2", a, b)
		}
		if err != nil {
			return Receipt{}, err
		}
		if !notifyPeer {
			return Receipt{}, nil
		}
		return Receipt{}, notifySocial(ctx, tx, a, b, "refresh")
	}
	if blocked {
		return Receipt{}, ErrMissing
	}
	var result Receipt
	var query string
	switch c.Type {
	case "friend_request":
		query = "insert into friendships(lo,hi,sender) values($1,$2,$3) on conflict do nothing"
	case "friend_accept":
		query = "update friendships set accepted=true where lo=$1 and hi=$2 and sender<>$3 and not accepted"
	case "friend_decline":
		query = "delete from friendships where lo=$1 and hi=$2 and sender<>$3 and not accepted"
	case "friend_cancel":
		query = "delete from friendships where lo=$1 and hi=$2 and sender=$3 and not accepted"
	case "friend_remove":
		query = "delete from friendships where lo=$1 and hi=$2 and $3 in (lo,hi) and accepted"
	default:
		result, err = invitation(ctx, tx, a, b, c)
		if err != nil {
			return Receipt{}, err
		}
	}
	if query != "" {
		tag, err := tx.Exec(ctx, query, lo, hi, a)
		if err != nil {
			return Receipt{}, err
		}
		if tag.RowsAffected() != 1 {
			return Receipt{}, ErrConflict
		}
	}
	return result, notifySocial(ctx, tx, a, b, c.Type)
}

func notifySocial(ctx context.Context, tx pgx.Tx, a, b, kind string) error {
	_, err := tx.Exec(ctx, `insert into outbox(player_id,payload)
 select id,jsonb_build_object('type','social','kind',$3::text,'player_id',case when id=$1 then $2 else $1 end)
 from players where id in ($1,$2)`, a, b, kind)
	return err
}

func invitation(ctx context.Context, tx pgx.Tx, a, b string, c Command) (Receipt, error) {
	lo, hi := min(a, b), max(a, b)
	seconds := c.TurnSeconds.seconds()
	if c.Type == "rematch" {
		if !uuid.MatchString(c.GameID) {
			return Receipt{}, ErrInvalid
		}
		err := tx.QueryRow(ctx, `select case when position->>'turn_seconds'='10' then 10 else 20 end
 from games where id=$1 and status='finished'
 and least(white_id,black_id)=$2 and greatest(white_id,black_id)=$3`, c.GameID, lo, hi).Scan(&seconds)
		if err != nil {
			return Receipt{}, missing(err)
		}
	}
	if c.Type == "invite" || c.Type == "rematch" {
		if _, err := tx.Exec(ctx, "delete from invitations where lo=$1 and hi=$2 and expires_at<=clock_timestamp()", lo, hi); err != nil {
			return Receipt{}, err
		}
		var r Receipt
		err := tx.QueryRow(ctx, `insert into invitations(lo,hi,sender,turn_seconds)
 select lo,hi,$3,$4 from friendships where lo=$1 and hi=$2 and accepted
 and not exists(select from seats where player_id in ($1,$2))
 on conflict(lo,hi) do nothing returning id`, lo, hi, a, seconds).Scan(&r.InviteID)
		if err == pgx.ErrNoRows {
			return Receipt{}, ErrConflict
		}
		if err != nil {
			return Receipt{}, err
		}
		_, err = tx.Exec(ctx, `insert into push_jobs(invite_id,session_hash)
 select $1,d.session_hash from push_devices d join sessions s on s.token_hash=d.session_hash
 where s.player_id=$2 and s.expires_at>now()`, r.InviteID, b)
		return r, err
	}
	if !uuid.MatchString(c.InviteID) {
		return Receipt{}, ErrInvalid
	}
	sender := b
	if c.Type == "cancel_invite" {
		sender = a
	}
	err := tx.QueryRow(ctx, `delete from invitations where lo=$1 and hi=$2 and sender=$3 and id=$4 and expires_at>clock_timestamp() returning turn_seconds`, lo, hi, sender, c.InviteID).Scan(&seconds)
	if err == pgx.ErrNoRows {
		return Receipt{}, ErrConflict
	}
	if err != nil {
		return Receipt{}, err
	}
	if c.Type != "accept_invite" {
		return Receipt{}, nil
	}
	r, err := createRoom(ctx, tx, b, seconds)
	if err != nil {
		return Receipt{}, err
	}
	g, err := lockGame(ctx, tx, r.GameID)
	if err != nil {
		return Receipt{}, err
	}
	return g.join(ctx, tx, a)
}

type Profile struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Rating int    `json:"rating"`
	Wins   int    `json:"wins"`
	Losses int    `json:"losses"`
}
type Contact struct {
	InviteTurnSeconds int `json:"invite_turn_seconds,omitempty"`
	Profile
	Relation string     `json:"relation"`
	Status   string     `json:"status,omitempty"`
	InviteID string     `json:"invite_id,omitempty"`
	Sender   string     `json:"invite_from,omitempty"`
	Expires  *time.Time `json:"expires_at,omitempty"`
}

func (s *Service) registered(ctx context.Context, a string) error {
	var ok bool
	err := s.pool.QueryRow(ctx, "select email is not null and not needs_name from players where id=$1", a).Scan(&ok)
	if err == nil && !ok {
		return ErrGuest
	}
	return err
}

func (s *Service) Search(ctx context.Context, a, q string) ([]Profile, error) {
	if err := s.registered(ctx, a); err != nil {
		return nil, err
	}
	q = strings.TrimSpace(q)
	if n := utf8.RuneCountInString(q); n < 2 || n > 24 || !utf8.ValidString(q) || strings.ContainsRune(q, 0) {
		return nil, ErrInvalid
	}
	rows, err := s.pool.Query(ctx, `select id,name,rating,wins,losses from players where email is not null and not needs_name
 and id<>$1 and not is_blocked($1,id) and lower(name) ^@ lower($2) order by lower(name),id limit 20`, a, q)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Profile])
}

func (s *Service) Social(ctx context.Context, a string) ([]Contact, error) {
	if err := s.registered(ctx, a); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(ctx, `with links as (
 select case when lo=$1 then hi else lo end as peer,
 case when accepted then 'friend' when sender=$1 then 'outgoing' else 'incoming' end as relation
 from friendships where lo=$1 or hi=$1
 union all select target,'blocked' from blocks where actor=$1)
 select p.id,p.name,p.rating,p.wins,p.losses,l.relation,
 case when l.relation<>'friend' then ''
 when coalesce(s.online_until,d.until_at,'-infinity')<=now() then 'offline'
 when s.player_id is null then 'online' when s.game_id is null then 'searching'
 when g.status='active' then 'playing' else 'waiting' end,
 coalesce(i.id::text,''),coalesce(i.sender::text,''),i.expires_at,coalesce(i.turn_seconds,0)
 from links l join players p on p.id=l.peer
 left join invitations i on i.lo=least($1,l.peer) and i.hi=greatest($1,l.peer) and i.expires_at>now()
 left join idle_presence d on d.player_id=l.peer left join seats s on s.player_id=l.peer
 left join games g on g.id=s.game_id order by lower(p.name),p.id`, a)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Contact, error) {
		var c Contact
		err := row.Scan(&c.ID, &c.Name, &c.Rating, &c.Wins, &c.Losses, &c.Relation, &c.Status, &c.InviteID, &c.Sender, &c.Expires, &c.InviteTurnSeconds)
		return c, err
	})
}
