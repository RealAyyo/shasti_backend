package auth

import (
	"errors"
	"net/http"
	"regexp"

	"github.com/jackc/pgx/v5"
)

var errGuestDevice = errors.New("registration_required")
var validDevice = regexp.MustCompile("^[!-~]+$")

func (s *Service) device(w http.ResponseWriter, r *http.Request) {
	if !s.allow(r, 60) {
		reply(w, nil, errRateLimited)
		return
	}
	id, err := s.Authenticate(r)
	if err != nil {
		reply(w, nil, err)
		return
	}
	hash, err := BearerHash(r)
	if err != nil {
		reply(w, nil, err)
		return
	}
	if r.Method == http.MethodDelete {
		_, err = s.pool.Exec(r.Context(), "delete from push_devices where session_hash=$1", hash)
	} else {
		var body struct {
			Token string `json:"token"`
		}
		if !read(w, r, &body) {
			return
		}
		if len(body.Token) < 20 || len(body.Token) > 2048 || !validDevice.MatchString(body.Token) {
			reply(w, nil, errInvalid)
			return
		}
		// READ COMMITTED: lock the session against logout. A token can only belong
		// to one current login. Moving it removes the previous login's queued jobs.
		ctx := r.Context()
		err = pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.ReadCommitted}, func(tx pgx.Tx) error {
			var account bool
			err := tx.QueryRow(ctx, `select p.email is not null from sessions s join players p on p.id=s.player_id
 where token_hash=$1 and player_id=$2 and expires_at>now() for update of s`, hash, id).Scan(&account)
			if err == pgx.ErrNoRows {
				return ErrUnauthorized
			}
			if err != nil {
				return err
			}
			if !account {
				return errGuestDevice
			}
			if _, err = tx.Exec(ctx, "delete from push_devices where token=$1 and session_hash<>$2", body.Token, hash); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `insert into push_devices values ($1,$2) on conflict(session_hash) do update set token=excluded.token`, hash, body.Token)
			return err
		})
	}
	if errors.Is(err, errGuestDevice) {
		write(w, http.StatusForbidden, map[string]string{"error": errGuestDevice.Error()})
		return
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
