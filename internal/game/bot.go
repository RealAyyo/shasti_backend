package game

import (
	"math"
	"math/rand/v2"
)

const winningScore = 100

// BotMove chooses a legal move, or the zero Move if none is available.
// The bot has no access to future dice. Levels affect tactical lookahead and
// the amount of variation among moves with similar evaluations.
func BotMove(s State, level int) Move {
	actions := s.actions()
	if len(actions) == 0 {
		return Move{}
	}
	if len(actions) == 1 {
		return actions[0].move()
	}

	level = max(1, min(3, level))
	noise := [...]float64{0, 1.8, 0.8, 0.25}[level]
	var best Move
	top := math.Inf(-1)
	for _, a := range actions {
		score := s.evaluate(a, level) + noise*rand.Float64()
		if score > top {
			top, best = score, a.move()
		}
	}
	return best
}

func (s State) evaluate(a action, level int) float64 {
	mover := s.Turn
	s.play(a, s.Deadline)
	if s.Reason != "" {
		switch s.Winner {
		case mover:
			return winningScore
		case "":
			return 0
		default:
			return -winningScore
		}
	}

	score := s.material(mover)
	if level == 1 {
		return score
	}

	// Model an ordinary non-double on the next turn. Consider the strongest
	// immediate capture or promotion, including a forced continuation.
	if s.Dice == [2]int{} {
		s.Dice = [2]int{1, 2}
	}
	replies := s.actions()
	if len(replies) == 0 {
		// A blockade wins unless a double allows a reinforcement.
		if s.current().Reserve == 0 {
			return winningScore
		}
		return winningScore / 2
	}
	var gain float64
	for _, reply := range replies {
		var value float64
		if reply.victim != none {
			value = weight(s.Board[reply.victim], reply.victim)
		}
		if reply.piece.king() && !s.Board[reply.from].king() {
			value += 0.6
		}
		gain = max(gain, value)
	}
	if mover == s.Turn {
		return score + gain
	}
	if level == 2 {
		return score - 0.6*gain
	}
	return score - gain
}

func (s *State) material(color Color) float64 {
	var score float64
	for i, p := range s.Board {
		if p == "" {
			continue
		}
		if p.color() == color {
			score += weight(p, i)
		} else {
			score -= weight(p, i)
		}
	}
	return score
}

func weight(p Piece, cell int) float64 {
	switch p {
	case WhiteKing, BlackKing:
		return 1.8
	case WhiteStriker, BlackStriker:
		return 1.4
	case WhitePawn:
		return 1 + 0.05*float64(cell/8)
	default:
		return 1 + 0.05*float64(7-cell/8)
	}
}
