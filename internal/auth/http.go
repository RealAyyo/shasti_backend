package auth

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/mail"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

var (
	validName  = regexp.MustCompile(`^[\pL\pN_-]{3,24}$`)
	shortCode  = regexp.MustCompile(`^[0-9]{4}$`)
	validCode  = regexp.MustCompile(`^[0-9]{6}$`)
	errInvalid = errors.New("invalid request")
)

func (s *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /v1/auth/guest", s.issueGuest)
	mux.HandleFunc("POST /v1/auth/request-code", s.send)
	mux.HandleFunc("POST /v1/auth/verify", s.exchange)
	mux.HandleFunc("POST /v1/auth/logout", s.logout)
	mux.HandleFunc("GET /v1/me", s.me)
	mux.HandleFunc("PUT /v1/me/device", s.device)
	mux.HandleFunc("DELETE /v1/me/device", s.device)
	mux.HandleFunc("PATCH /v1/me", s.rename)
	mux.HandleFunc("GET /v1/players/{id}", s.public)
}

func (s *Service) issueGuest(w http.ResponseWriter, r *http.Request) {
	if !s.allow(r, 30) {
		reply(w, nil, errRateLimited)
		return
	}
	issued, err := s.guest(r.Context())
	reply(w, issued, err)
}

func (s *Service) send(w http.ResponseWriter, r *http.Request) {
	if !s.allow(r, 10) {
		reply(w, nil, errRateLimited)
		return
	}
	var data struct {
		Email string `json:"email"`
	}
	if !read(w, r, &data) {
		return
	}
	email := strings.ToLower(strings.TrimSpace(data.Email))
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email || len(email) > 254 || strings.ContainsAny(email, "\r\n<>") {
		reply(w, nil, errInvalid)
		return
	}
	ticket, err := s.requestCode(r.Context(), email)
	reply(w, ticket, err)
}

func (s *Service) exchange(w http.ResponseWriter, r *http.Request) {
	if !s.allow(r, 40) {
		reply(w, nil, errRateLimited)
		return
	}
	var v verification
	if !read(w, r, &v) {
		return
	}
	if len(v.Challenge) != 43 || (!validCode.MatchString(v.Code) && !shortCode.MatchString(v.Code)) || v.Name != "" && !validName.MatchString(v.Name) {
		reply(w, nil, errInvalid)
		return
	}
	var hash []byte
	if len(r.Header.Values("Authorization")) > 0 {
		var err error
		hash, err = BearerHash(r)
		if err != nil {
			reply(w, nil, err)
			return
		}
	}
	issued, err := s.verify(r.Context(), v, hash)
	reply(w, issued, err)
}

func (s *Service) logout(w http.ResponseWriter, r *http.Request) {
	hash, err := BearerHash(r)
	if err == nil {
		_, err = s.pool.Exec(r.Context(), "DELETE FROM sessions WHERE token_hash=$1", hash)
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Service) me(w http.ResponseWriter, r *http.Request) {
	hash, err := BearerHash(r)
	if err != nil {
		reply(w, nil, err)
		return
	}
	p, err := scanPlayer(s.pool.QueryRow(r.Context(), `
		SELECT `+playerFields+` FROM players
		WHERE id = (SELECT player_id FROM sessions WHERE token_hash=$1 AND expires_at>statement_timestamp())
		AND NOT is_bot`, hash))
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrUnauthorized
	}
	reply(w, p, err)
}

func (s *Service) rename(w http.ResponseWriter, r *http.Request) {
	id, err := s.authenticate(r, true)
	if err != nil {
		reply(w, nil, err)
		return
	}
	var data struct {
		Name string `json:"name"`
	}
	if !read(w, r, &data) {
		return
	}
	if !validName.MatchString(data.Name) {
		reply(w, nil, errInvalid)
		return
	}
	p, err := scanPlayer(s.pool.QueryRow(r.Context(), `
		UPDATE players SET name=$2,needs_name=false WHERE id=$1 AND email IS NOT NULL AND NOT is_bot
		RETURNING `+playerFields, id, data.Name))
	if errors.Is(err, pgx.ErrNoRows) {
		write(w, http.StatusForbidden, map[string]string{"error": "registration_required"})
		return
	}
	reply(w, p, err)
}

func (s *Service) public(w http.ResponseWriter, r *http.Request) {
	actor, err := s.Authenticate(r)
	if err != nil {
		reply(w, nil, err)
		return
	}
	var id pgtype.UUID
	if err := id.Scan(r.PathValue("id")); err != nil {
		reply(w, nil, errInvalid)
		return
	}
	p, err := scanPlayer(s.pool.QueryRow(r.Context(), "SELECT "+playerFields+" FROM players WHERE id=$1 AND NOT needs_name AND NOT is_blocked($1,$2)", id, actor))
	reply(w, p.profile, err)
}

func read(w http.ResponseWriter, r *http.Request, dest any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(dest) != nil || d.Decode(new(any)) != io.EOF {
		reply(w, nil, errInvalid)
		return false
	}
	return true
}

func reply(w http.ResponseWriter, data any, err error) {
	if err == nil {
		write(w, http.StatusOK, data)
		return
	}
	status, key := http.StatusInternalServerError, "internal"
	var pgErr *pgconn.PgError
	switch {
	case errors.Is(err, ErrNameRequired):
		status, key = http.StatusForbidden, ErrNameRequired.Error()
	case errors.Is(err, ErrUnauthorized):
		status, key = http.StatusUnauthorized, "unauthorized"
	case errors.Is(err, errInvalid):
		status, key = http.StatusBadRequest, "invalid_request"
	case errors.Is(err, errRateLimited):
		status, key = http.StatusTooManyRequests, "rate_limited"
	case errors.Is(err, errDelivery):
		status, key = http.StatusServiceUnavailable, "email_unavailable"
	case errors.Is(err, pgx.ErrNoRows):
		status, key = http.StatusNotFound, "not_found"
	case errors.As(err, &pgErr) && pgErr.Code == "23505":
		status, key = http.StatusConflict, "conflict"
	}
	write(w, status, map[string]string{"error": key})
}

func write(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

// OTP budgets and email cooldowns are additionally enforced in PostgreSQL.
func (s *Service) allow(r *http.Request, maximum int) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	key := r.Pattern + " " + host
	return s.limits.Allow(key, maximum)
}
