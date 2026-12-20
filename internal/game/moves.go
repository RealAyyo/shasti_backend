package game

type Move struct {
	From string `json:"from"` // Empty for a reinforcement.
	To   string `json:"to"`
}

// Internal actions retain enough information to apply the move without
// retracing its path. A striker or a 6-6 reinforcement may land on the victim.
type action struct {
	from, to, victim int
	piece            Piece
}

const none = -1

var squares = func() [64]string {
	var names [64]string
	for i := range names {
		names[i] = string([]byte{'A' + byte(i%8), '1' + byte(i/8)})
	}
	return names
}()

var diagonals = [4][2]int{{1, 1}, {-1, 1}, {1, -1}, {-1, -1}}

func shift(from, dx, dy int) int {
	x, y := from%8+dx, from/8+dy
	if x < 0 || x >= 8 || y < 0 || y >= 8 {
		return none
	}
	return 8*y + x
}

func (a action) move() Move {
	m := Move{To: squares[a.to]}
	if a.from != none {
		m.From = squares[a.from]
	}
	return m
}

func promoted(piece Piece, to int) Piece {
	switch {
	case piece == WhitePawn && to/8 == 7:
		return WhiteKing
	case piece == BlackPawn && to/8 == 0:
		return BlackKing
	default:
		return piece
	}
}

// Legal lists actions only after a roll and before the game ends.
func (s State) Legal() []Move {
	actions := s.actions()
	moves := make([]Move, len(actions))
	for i, a := range actions {
		moves[i] = a.move()
	}
	return moves
}

func (s *State) actions() []action {
	if s.Preparing || s.Reason != "" || s.Dice == [2]int{} {
		return nil
	}
	if forced := s.captures(); len(forced) > 0 || s.ForcedFrom != "" {
		return forced
	}

	var moves []action
	last := s.count(s.Turn) == 1
	for from, p := range s.Board {
		if p.color() != s.Turn {
			continue
		}
		if p.striker() {
			moves = s.strikerMoves(moves, from, p)
		} else {
			moves = s.steps(moves, from, p, last)
		}
	}
	return s.reinforcements(moves)
}

func (s *State) captures() []action {
	var moves []action
	for from, p := range s.Board {
		if p.color() != s.Turn || p.striker() {
			continue
		}
		if s.ForcedFrom != "" && squares[from] != s.ForcedFrom {
			continue
		}
		for _, d := range diagonals {
			victim := shift(from, d[0], d[1])
			if victim != none && p.king() && s.Board[victim] == "" {
				victim = shift(victim, d[0], d[1])
			}
			if victim == none || s.Board[victim].color() != s.Turn.Other() {
				continue
			}
			to := shift(victim, d[0], d[1])
			if to != none && s.Board[to] == "" {
				moves = append(moves, action{from, to, victim, promoted(p, to)})
			}
		}
	}
	return moves
}

func (s *State) steps(moves []action, from int, p Piece, last bool) []action {
	for _, d := range diagonals {
		backward := p == WhitePawn && d[1] < 0 || p == BlackPawn && d[1] > 0
		if backward && !last {
			continue
		}
		to := shift(from, d[0], d[1])
		if to == none || s.Board[to] != "" {
			continue
		}
		moves = append(moves, action{from, to, none, promoted(p, to)})
		if p.king() {
			far := shift(to, d[0], d[1])
			if far != none && s.Board[far] == "" {
				moves = append(moves, action{from, far, none, p})
			}
		}
	}
	return moves
}

func (s *State) strikerMoves(moves []action, from int, p Piece) []action {
	for _, d := range [4][2]int{{0, 2}, {0, -2}, {2, 0}, {-2, 0}} {
		to := shift(from, d[0], d[1])
		if to == none || s.Board[to].color() == s.Turn || s.Board[to].striker() {
			continue
		}
		victim := none
		if s.Board[to] != "" {
			victim = to
		}
		moves = append(moves, action{from, to, victim, p})
	}
	return moves
}

func (s *State) reinforcements(moves []action) []action {
	side := s.current()
	if side.Reserve == 0 || s.Dice[0] != s.Dice[1] {
		return moves
	}
	first, pawn, striker := 0, WhitePawn, WhiteStriker
	if s.Turn == Black {
		first, pawn, striker = 57, BlackPawn, BlackStriker
	}
	piece := pawn
	if s.Dice[0] == 3 && !side.StrikerUsed {
		piece = striker
	}
	for to := first; to < first+8; to += 2 {
		victim := none
		if s.Board[to] != "" {
			if s.Dice[0] != 6 || s.Board[to].color() == s.Turn {
				continue
			}
			victim = to
		}
		moves = append(moves, action{none, to, victim, piece})
	}
	return moves
}
