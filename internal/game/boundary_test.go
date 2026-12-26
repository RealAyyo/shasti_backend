package game

import (
	"testing"
	"time"
)

// The random game generator rarely reaches a blockade. Enumerate blocked
// positions on both edges with every relevant class of roll and occupancy.
func TestБлокировкаИПодкреплениеНаОбеихСторонах(t *testing.T) {
	results := map[string]int{}
	for _, turn := range []Color{White, Black} {
		for occupied := range 4 {
			for _, reserve := range []int{0, 1} {
				for _, dice := range [][2]int{{1, 2}, {2, 2}, {3, 3}, {6, 6}} {
					outcome := checkBlockade(t, turn, occupied, reserve, dice)
					results[outcome]++
				}
			}
		}
	}
	t.Logf("blocked positions: %v", results)
}

func checkBlockade(t *testing.T, turn Color, occupied, reserve int, dice [2]int) string {
	t.Helper()
	state := blockedPosition(turn, occupied, reserve)
	roll(t, &state, dice[0], dice[1])
	spots := [2]string{"E1", "G1"}
	if turn == Black {
		spots = [2]string{"D8", "B8"}
	}

	var spawns []Move
	for index, spot := range spots {
		free := occupied&(1<<index) == 0
		if reserve > 0 && dice[0] == dice[1] && (free || dice[0] == 6) {
			spawns = append(spawns, Move{To: spot})
		}
	}
	expectMoves(t, state, spawns...)
	if len(spawns) == 0 {
		if state.Reason != "blocked" || state.Winner != turn.Other() {
			t.Fatal(state)
		}
		return "blocked"
	}
	if state.Reason != "" || state.Winner != "" {
		t.Fatal(state)
	}
	for _, m := range spawns {
		s := state
		play(t, &s, m.From, m.To)
		if pieces(s, turn) != 3 || s.Turn != turn.Other() {
			t.Fatal(s)
		}
	}
	return map[int]string{2: "pawn", 3: "striker", 6: "strong"}[dice[0]]
}

func blockedPosition(turn Color, occupied, reserve int) State {
	pieces := map[string]Piece{"A1": WhitePawn, "C1": WhitePawn, "B2": BlackPawn, "D2": BlackPawn, "A3": BlackPawn, "C3": BlackPawn, "E3": BlackPawn}
	for i, spot := range []string{"E1", "G1"} {
		if occupied&(1<<i) != 0 {
			pieces[spot] = BlackKing
		}
	}
	s := position(pieces)
	s.Turn = turn
	s.White.Reserve = reserve
	s.Black.Reserve = reserve
	if turn == Black {
		original := s.Board
		for i, p := range original {
			switch p {
			case WhitePawn:
				s.Board[63-i] = BlackPawn
			case BlackPawn:
				s.Board[63-i] = WhitePawn
			case BlackKing:
				s.Board[63-i] = WhiteKing
			default:
				s.Board[63-i] = ""
			}
		}
	}
	return s
}

func TestТретийПропускВажнееЛимитаХодов(t *testing.T) {
	for _, turn := range []Color{White, Black} {
		for missed := range 3 {
			for _, number := range []int{119, 120} {
				s := New(start)
				s.Dice = [2]int{1, 2}
				s.MoveNumber = number
				s.Turn = turn
				s.White.Timeouts = missed
				s.Black.Timeouts = missed
				if err := s.Timeout(s.Deadline); err != nil {
					t.Fatal(err)
				}
				switch {
				case missed == 2:
					if s.Reason != "timeout" || s.Winner != turn.Other() {
						t.Fatal(s)
					}
				case number == 120:
					if s.Reason != "move_limit" || s.Winner != "" {
						t.Fatal(s)
					}
				default:
					if s.Reason != "" || s.MoveNumber != 120 || s.Turn != turn.Other() {
						t.Fatal(s)
					}
				}
			}
		}
	}
}

func TestДедлайнНеЗависитОтЧасовогоПояса(t *testing.T) {
	local := start.In(time.FixedZone("MSK", 3*3600))
	state := New(local)
	if state.Deadline != start.Add(30*time.Second) {
		t.Fatal(state.Deadline)
	}
	roll(t, &state, 1, 2)
	if err := state.Play(Move{"D2", "E3"}, local.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if state.Deadline != start.Add(31*time.Second) {
		t.Fatal(state.Deadline)
	}
}

func TestБотВыбираетНичьюВместоПоражения(t *testing.T) {
	s := position(map[string]Piece{"A1": WhitePawn, "F8": BlackPawn, "H8": BlackPawn})
	s.MoveNumber = 120
	if BotMove(s, 1) != (Move{}) {
		t.Fatal("bot moved without a roll")
	}
	roll(t, &s, 3, 3)
	for level := 1; level <= 3; level++ {
		after := s
		m := BotMove(s, level)
		play(t, &after, m.From, m.To)
		if after.Reason != "move_limit" || after.Winner != "" || after.Winner.Other() != "" {
			t.Fatal(after)
		}
	}
}

func TestБотВидитБлокировкуСоперника(t *testing.T) {
	for _, reserve := range []int{0, 1} {
		s := blockedPosition(Black, 0, reserve)
		s.Turn = White
		s.Board[0] = WhitePawn
		roll(t, &s, 1, 2)
		m := BotMove(s, 3)
		play(t, &s, m.From, m.To)
		roll(t, &s, 1, 2)
		if s.Reason != "blocked" || s.Winner != White {
			t.Fatal(s)
		}
	}
}
