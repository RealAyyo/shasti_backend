package arena

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

type Report struct {
	Reason  string `json:"reason"`
	GameID  string `json:"game_id,omitempty"`
	Comment string `json:"comment,omitempty"`
}

func (s *Service) Report(ctx context.Context, actor, target string, r Report) error {
	r.Comment = strings.TrimSpace(r.Comment)
	if !uuid.MatchString(target) || actor == target || r.GameID != "" && !uuid.MatchString(r.GameID) ||
		utf8.RuneCountInString(r.Comment) > 500 || strings.ContainsRune(r.Comment, 0) {
		return ErrInvalid
	}
	switch r.Reason {
	case "abuse", "inappropriate_name", "cheating", "spam":
	case "other":
		if r.Comment == "" {
			return ErrInvalid
		}
	default:
		return ErrInvalid
	}

	// READ COMMITTED: serialize the daily budget per reporter, across API
	// replicas. KEY SHARE on the target prevents deletion during the insert.
	return s.write(ctx, func(tx pgx.Tx) error {
		var name string
		err := tx.QueryRow(ctx, `select t.name from players p,players t
 where p.id=$1 and t.id=$2 and not t.needs_name
 for no key update of p for key share of t`, actor, target).Scan(&name)
		if err != nil {
			return missing(err)
		}
		if r.GameID != "" {
			var paired bool
			err = tx.QueryRow(ctx, `select exists(select from games where id=$1
 and status in ('active','finished') and $2 in (white_id,black_id) and $3 in (white_id,black_id))`, r.GameID, actor, target).Scan(&paired)
			if err != nil {
				return err
			}
			if !paired {
				return ErrMissing
			}
		}
		var duplicate, limited bool
		err = tx.QueryRow(ctx, `select exists(select from player_reports
 where reporter_id=$1 and target_id=$2 and reason=$3 and status='open'
 and game_id is not distinct from nullif($4,'')::uuid),
 (select count(*)>=10 from player_reports where reporter_id=$1 and created_at>statement_timestamp()-interval '24 hours')`,
			actor, target, r.Reason, r.GameID).Scan(&duplicate, &limited)
		if err != nil || duplicate {
			return err
		}
		if limited {
			return ErrLimited
		}
		_, err = tx.Exec(ctx, `insert into player_reports(reporter_id,target_id,target_name,reason,game_id,comment)
 values($1,$2,$3,$4,nullif($5,'')::uuid,$6)`, actor, target, name, r.Reason, r.GameID, r.Comment)
		return err
	})
}
