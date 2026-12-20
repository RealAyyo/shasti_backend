package arena

import (
	"context"
	"encoding/base64"
	"strings"
	"time"

	"github.com/RealAyyo/shasti_backend/internal/game"
	"github.com/jackc/pgx/v5"
)

type Player struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Rating     int    `json:"rating"`
	Delta      int    `json:"delta"`
	Ready      bool   `json:"ready,omitempty"`
	Deleted    bool   `json:"deleted,omitempty"`
	bot        bool
	formations bool
	formation  string
	until      time.Time
}

type View struct {
	TurnSeconds int         `json:"turn_seconds,omitempty"`
	ID          string      `json:"id"`
	Status      string      `json:"status"`
	Version     int         `json:"version"`
	Rated       bool        `json:"rated"`
	Code        string      `json:"code,omitempty"`
	White       Player      `json:"white"`
	Black       Player      `json:"black"`
	State       *game.State `json:"state,omitempty"`
	Winner      game.Color  `json:"winner,omitempty"`
	Reason      string      `json:"reason,omitempty"`
	Legal       []game.Move `json:"legal,omitzero"`
	Started     *time.Time  `json:"started_at,omitempty"`
	Finished    *time.Time  `json:"finished_at,omitempty"`
	next        *time.Time
	now         time.Time
}

type Current struct {
	Status string     `json:"status"`
	Rated  bool       `json:"rated,omitempty"`
	Since  *time.Time `json:"since,omitempty"`
	Game   *View      `json:"game,omitempty"`
}

const columns = `select g.id,g.status,case when g.status='waiting' then coalesce(g.room_turn_seconds,20) else 0 end,g.version,g.rated,coalesce(g.code,''),
 coalesce(g.white_id::text,''),coalesce(w.name,''),g.white_rating,g.white_delta,coalesce(w.is_bot,false),
 coalesce(g.black_id::text,''),coalesce(b.name,''),g.black_rating,g.black_delta,coalesce(b.is_bot,false),
 g.position,g.started_at,g.finished_at,g.next_at,
 coalesce(sw.formation is not null or (sw.ready and sw.online_until>now()),false),
 coalesce(sb.formation is not null or (sb.ready and sb.online_until>now()),false)
 from games g left join players w on w.id=g.white_id left join players b on b.id=g.black_id
 left join seats sw on sw.player_id=g.white_id and sw.game_id=g.id
 left join seats sb on sb.player_id=g.black_id and sb.game_id=g.id `

func scanGame(row pgx.Row) (View, error) {
	var g View
	w, b := &g.White, &g.Black
	err := row.Scan(&g.ID, &g.Status, &g.TurnSeconds, &g.Version, &g.Rated, &g.Code,
		&w.ID, &w.Name, &w.Rating, &w.Delta, &w.bot,
		&b.ID, &b.Name, &b.Rating, &b.Delta, &b.bot,
		&g.State, &g.Started, &g.Finished, &g.next, &w.Ready, &b.Ready)
	if err == nil && g.Status == "active" {
		g.Legal = g.legal()
	}
	if err == nil && (g.Status == "finished" || g.Status == "canceled") {
		if w.ID == "" {
			*w = deletedPlayer()
		}
		if b.ID == "" && g.Status == "finished" {
			*b = deletedPlayer()
		}
	}
	return g, missing(err)
}

func lockGame(ctx context.Context, tx pgx.Tx, id string) (View, error) {
	g, err := scanGame(tx.QueryRow(ctx, columns+"where g.id=$1 for update of g", id))
	if err != nil {
		return View{}, err
	}
	rows, err := tx.Query(ctx, `select player_id,online_until,ready,formations,coalesce(formation,'') from seats where game_id=$1 order by player_id for update`, id)
	if err != nil {
		return View{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var player string
		var until time.Time
		var ready, formations bool
		var choice string
		if err := rows.Scan(&player, &until, &ready, &formations, &choice); err != nil {
			return View{}, err
		}
		p := g.player(player)
		p.until, p.Ready = until, ready || choice != ""
		p.formations, p.formation = formations, choice
	}
	if err := rows.Err(); err != nil {
		return View{}, err
	}
	g.now = time.Now().UTC().Truncate(time.Microsecond)
	return g, nil
}

func (g *View) includes(actor string) bool { return actor == g.White.ID || actor == g.Black.ID }

func (g *View) player(id string) *Player {
	if g.White.ID == id {
		return &g.White
	}
	return &g.Black
}

func (g *View) turn() *Player {
	if g.State.Turn == game.White {
		return &g.White
	}
	return &g.Black
}

func (s *Service) Game(ctx context.Context, actor, id string) (View, error) {
	if !uuid.MatchString(id) {
		return View{}, ErrMissing
	}
	return scanGame(s.pool.QueryRow(ctx, columns+"where g.id=$1 and $2 in (g.white_id,g.black_id)", id, actor))
}

func (s *Service) Current(ctx context.Context, actor string) (Current, error) {
	var c Current
	var id *string
	err := s.pool.QueryRow(ctx, "select game_id,rated,entered_at from seats where player_id=$1", actor).Scan(&id, &c.Rated, &c.Since)
	if err == pgx.ErrNoRows {
		return Current{Status: "idle"}, nil
	}
	if err != nil {
		return c, err
	}
	if id == nil {
		c.Status = "queue"
		return c, nil
	}
	v, err := s.Game(ctx, actor, *id)
	return Current{Status: v.Status, Game: &v}, err
}

type Page struct {
	Games []View `json:"games"`
	Next  string `json:"next,omitempty"`
}

func (s *Service) History(ctx context.Context, actor, cursor string, limit int) (Page, error) {
	return s.ProfileHistory(ctx, actor, actor, cursor, limit)
}

func (s *Service) ProfileHistory(ctx context.Context, viewer, actor, cursor string, limit int) (Page, error) {
	if !uuid.MatchString(actor) {
		return Page{}, ErrMissing
	}
	if limit < 1 || limit > 100 {
		return Page{}, ErrInvalid
	}
	var at *time.Time
	var id *string
	if cursor != "" {
		data, err := base64.RawURLEncoding.DecodeString(cursor)
		stamp, key, ok := strings.Cut(string(data), "|")
		if err != nil || !ok || !uuid.MatchString(key) {
			return Page{}, ErrInvalid
		}
		parsed, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return Page{}, ErrInvalid
		}
		at, id = &parsed, &key
	}
	rows, err := s.pool.Query(ctx, columns+`where g.status='finished' and $1 in (g.white_id,g.black_id)
 and ($5::uuid=$1 or can_view($5,$1,case when g.white_id=$1 then g.black_id else g.white_id end,false))
 and ($2::timestamptz is null or (g.finished_at,g.id)<($2,$3::uuid))
 order by g.finished_at desc,g.id desc limit $4`, actor, at, id, limit+1, viewer)
	if err != nil {
		return Page{}, err
	}
	defer rows.Close()
	p := Page{Games: make([]View, 0, limit)}
	for rows.Next() {
		if len(p.Games) == limit {
			last := p.Games[limit-1]
			p.Next = base64.RawURLEncoding.EncodeToString([]byte(last.Finished.UTC().Format(time.RFC3339Nano) + "|" + last.ID))
			break
		}
		g, err := scanGame(rows)
		if err != nil {
			return Page{}, err
		}
		g.Winner, g.Reason = g.State.Winner, g.State.Reason
		g.State = nil
		p.Games = append(p.Games, g)
	}
	return p, rows.Err()
}

type Step struct {
	Version int        `json:"version"`
	Kind    string     `json:"kind"`
	At      time.Time  `json:"at"`
	State   game.State `json:"state"`
}

func (s *Service) Replay(ctx context.Context, actor, id string) ([]Step, error) {
	return s.ProfileReplay(ctx, actor, actor, id)
}

func (s *Service) ProfileReplay(ctx context.Context, viewer, actor, id string) ([]Step, error) {
	if !uuid.MatchString(actor) || !uuid.MatchString(id) {
		return nil, ErrMissing
	}
	rows, err := s.pool.Query(ctx, `select s.version,s.kind,s.at,s.position from game_steps s
 join games g on g.id=s.game_id where g.id=$1 and $2 in (g.white_id,g.black_id) and
 ($3::uuid=$2 or (g.status='finished' and can_view($3,$2,case when g.white_id=$2 then g.black_id else g.white_id end,false)))
 order by s.version`, id, actor, viewer)
	if err != nil {
		return nil, err
	}
	steps, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Step])
	if err == nil && len(steps) == 0 {
		return nil, ErrMissing
	}
	return steps, err
}
