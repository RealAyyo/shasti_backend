// Package game implements the SHASTI rules. State is a value snapshot, safe to
// copy for validation, bot evaluation or replay without sharing mutable data.
package game

import (
	"errors"
	"math/rand/v2"
	"time"
)

type Color string

const (
	White     Color = "white"
	Black     Color = "black"
	turnLimit       = 120
)

func (c Color) Other() Color {
	switch c {
	case White:
		return Black
	case Black:
		return White
	default:
		return ""
	}
}

type Piece string

const (
	WhitePawn    Piece = "white_pawn"
	WhiteKing    Piece = "white_king"
	WhiteStriker Piece = "white_striker"
	BlackPawn    Piece = "black_pawn"
	BlackKing    Piece = "black_king"
	BlackStriker Piece = "black_striker"
)

func (p Piece) color() Color {
	switch p {
	case WhitePawn, WhiteKing, WhiteStriker:
		return White
	case BlackPawn, BlackKing, BlackStriker:
		return Black
	default:
		return ""
	}
}

func (p Piece) striker() bool { return p == WhiteStriker || p == BlackStriker }
func (p Piece) king() bool    { return p == WhiteKing || p == BlackKing }

type Side struct {
	Reserve     int  `json:"reserve"`
	StrikerUsed bool `json:"striker_used"`
	Timeouts    int  `json:"timeouts"`
}

type State struct {
	Preparing    bool      `json:"preparing,omitempty"`
	Board        [64]Piece `json:"board"` // A1, B1, ... H1, A2, ... H8.
	White        Side      `json:"white"`
	Black        Side      `json:"black"`
	Turn         Color     `json:"turn"`
	ClockVersion int       `json:"clock_version,omitempty"`
	TurnSeconds  int       `json:"turn_seconds,omitempty"`
	Deadline     time.Time `json:"deadline"`
	Dice         [2]int    `json:"dice"`
	MoveNumber   int       `json:"move_number"`
	ForcedFrom   string    `json:"forced_from"`
	Winner       Color     `json:"winner"`
	Reason       string    `json:"reason"` // Empty while active. A draw has a reason and no winner.
}

func New(now time.Time) State {
	return NewMatch(now, 30)
}

// NewMatch selects the clock on the server and freezes it in every position.
func NewMatch(now time.Time, seconds int) State {
	return State{
		Board: [64]Piece{
			0: WhitePawn, 2: WhitePawn, 4: WhitePawn, // A1 C1 E1
			9: WhitePawn, 11: WhitePawn, // B2 D2
			50: BlackPawn, 52: BlackPawn, // C7 E7
			57: BlackPawn, 59: BlackPawn, 61: BlackPawn, // B8 D8 F8
		},
		White: Side{Reserve: 7}, Black: Side{Reserve: 7},
		ClockVersion: 2, Turn: White, MoveNumber: 1, TurnSeconds: seconds,
		Deadline: now.UTC().Add(time.Duration(seconds) * time.Second),
	}
}

func (s *State) current() *Side {
	if s.Turn == White {
		return &s.White
	}
	return &s.Black
}

func (s *State) count(color Color) int {
	total := 0
	for _, p := range s.Board {
		if p.color() == color {
			total++
		}
	}
	return total
}

// Roll applies a server-generated pair or a recorded roll. The caller must
// settle overdue timers before rolling. A double may prevent a blocked loss.
func (s *State) Roll(dice [2]int, now time.Time) error {
	if !now.Before(s.Deadline) {
		return errors.New("turn expired")
	}
	if s.Preparing || s.Reason != "" || s.Dice != [2]int{} {
		return errors.New("roll not allowed")
	}
	for _, die := range dice {
		if die < 1 || die > 6 {
			return errors.New("invalid die")
		}
	}
	s.Dice = dice
	if len(s.actions()) == 0 {
		s.Lose(s.Turn, "blocked")
	} else if s.ClockVersion == 2 {
		s.Deadline = now.UTC().Add(time.Duration(s.TurnSeconds)*time.Second + 650*time.Millisecond)
	}
	return nil
}

// Play applies one legal action. Captures and the resulting piece are inferred
// from the position, never supplied by the client.
func (s *State) Play(move Move, now time.Time) error {
	if !now.Before(s.Deadline) {
		return errors.New("turn expired")
	}
	for _, a := range s.actions() {
		if a.move() == move {
			s.play(a, now)
			return nil
		}
	}
	return errors.New("illegal move")
}

func (s *State) play(a action, now time.Time) {
	side := s.current()
	if a.from == none {
		side.Reserve--
		if a.piece.striker() {
			side.StrikerUsed = true
		}
	} else {
		s.Board[a.from] = ""
	}
	if a.victim != none {
		s.Board[a.victim] = ""
	}
	s.Board[a.to] = a.piece
	s.ForcedFrom = ""

	if a.victim != none {
		if s.count(s.Turn.Other()) == 0 {
			side.Timeouts = 0
			s.Lose(s.Turn.Other(), "elimination")
			return
		}
		if a.from != none && !a.piece.striker() {
			s.ForcedFrom = squares[a.to]
			if len(s.captures()) > 0 {
				if s.ClockVersion == 2 {
					s.Deadline = s.Deadline.Add(3 * time.Second)
				}
				return
			}
		}
	}

	side.Timeouts = 0
	s.endTurn(now)
}

func (s *State) Timeout(now time.Time) error {
	return s.timeout(now, RollDice, rand.IntN)
}

func (s *State) timeout(now time.Time, roll func() [2]int, pick func(int) int) error {
	if s.Preparing || s.Reason != "" || now.Before(s.Deadline) {
		return errors.New("timeout not due")
	}
	side := s.current()
	side.Timeouts++
	if side.Timeouts >= 3 {
		s.Lose(s.Turn, "timeout")
		return nil
	}
	if s.Dice == [2]int{} {
		s.Dice = roll()
	}
	// Neither a late worker nor forced jumps buy extra time for the next turn.
	expired := s.Deadline
	missed := side.Timeouts
	for {
		moves := s.actions()
		if len(moves) == 0 {
			s.Lose(s.Turn, "blocked")
			return nil
		}
		s.play(moves[pick(len(moves))], expired)
		if s.ForcedFrom == "" {
			break
		}
	}
	// Only completing a turn manually clears the player's timeout streak.
	side.Timeouts = missed
	return nil
}

func (s *State) endTurn(at time.Time) {
	s.ForcedFrom = ""
	s.Dice = [2]int{}
	if s.MoveNumber >= turnLimit {
		s.Reason = "move_limit"
		white, black := s.count(White), s.count(Black)
		switch {
		case white > black:
			s.Winner = White
		case black > white:
			s.Winner = Black
		}
		return
	}
	s.Turn = s.Turn.Other()
	s.MoveNumber++
	seconds := s.TurnSeconds
	if seconds == 0 {
		// Matches created before clocks were introduced keep their original minute.
		seconds = 60
	}
	s.Deadline = at.UTC().Add(time.Duration(seconds) * time.Second)
}

func (s *State) Lose(loser Color, reason string) {
	if s.Reason != "" || loser.Other() == "" || reason == "" {
		return
	}
	s.Winner = loser.Other()
	s.Reason = reason
	s.ForcedFrom = ""
}
