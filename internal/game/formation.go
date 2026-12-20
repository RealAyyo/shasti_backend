package game

import (
	"errors"
	"time"
)

// Formation names and pending choices never enter the serialized State.
var formations = map[string][5]int{
	"classic":  {0, 2, 4, 9, 11},
	"attack":   {2, 4, 9, 11, 13},
	"fortress": {0, 2, 4, 6, 11},
}

func ValidFormation(name string) bool {
	_, ok := formations[name]
	return ok
}

func NewPreparation(now time.Time, rated, blitz bool) State {
	s := NewMatch(now, rated, blitz)
	s.Board = [64]Piece{}
	s.Preparing = true
	s.Deadline = now.UTC().Add(15 * time.Second)
	return s
}

// Reveal opens both armies together. An unset choice defaults to classic.
func (s *State) Reveal(white, black string, now time.Time) error {
	if !s.Preparing {
		return errors.New("not preparing")
	}
	if white == "" {
		white = "classic"
	}
	if black == "" {
		black = "classic"
	}
	w, okW := formations[white]
	b, okB := formations[black]
	if !okW || !okB {
		return errors.New("invalid formation")
	}
	for i := range w {
		s.Board[w[i]] = WhitePawn
		s.Board[63-b[i]] = BlackPawn
	}
	s.Preparing = false
	s.Deadline = now.UTC().Add(time.Duration(s.TurnSeconds) * time.Second)
	return nil
}
