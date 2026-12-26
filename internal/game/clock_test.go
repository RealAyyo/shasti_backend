package game

import (
	"testing"
	"time"
)

func TestОкнаБроскаИСерии(t *testing.T) {
	for _, seconds := range []int{10, 15, 20, 30} {
		for i := range 500 {
			s := NewMatch(start, seconds)
			before := s
			if s.ClockVersion != 2 || s.Roll([2]int{1, 2}, s.Deadline) == nil || s != before {
				t.Fatal(s)
			}
			now := s.Deadline.Add(-time.Duration(i+1) * time.Microsecond)
			if s.Roll([2]int{1, 2}, now) != nil || s.Deadline != now.Add(time.Duration(seconds)*time.Second+650*time.Millisecond) {
				t.Fatal(i, s)
			}
		}
	}
	for _, version := range []int{0, 2} {
		s := position(map[string]Piece{"A1": WhitePawn, "B2": BlackPawn, "D4": BlackPawn, "F6": BlackPawn})
		s.ClockVersion = version
		want := s.Deadline
		roll(t, &s, 1, 2)
		if version == 2 {
			want = want.Add(650 * time.Millisecond)
		}
		if s.Deadline != want {
			t.Fatal(s)
		}
		for i, m := range []Move{{"A1", "C3"}, {"C3", "E5"}, {"E5", "G7"}} {
			play(t, &s, m.From, m.To)
			if version == 2 && i < 2 {
				want = want.Add(3 * time.Second)
			}
			if s.Deadline != want {
				t.Fatal(version, i, s)
			}
		}
		if s.Reason != "elimination" {
			t.Fatal(s)
		}
	}
}

func TestАвтоходИспользуетВыпавшуюПару(t *testing.T) {
	for _, turn := range []Color{White, Black} {
		for _, dice := range [][2]int{{1, 2}, {3, 3}, {6, 6}} {
			for _, rolled := range []bool{false, true} {
				s := blockedPosition(turn, 0, 1)
				if rolled {
					s.Dice = dice
				}
				rolls := 0
				err := s.timeout(s.Deadline, func() [2]int { rolls++; return dice }, func(n int) int { return n - 1 })
				if err != nil || rolled && rolls != 0 || !rolled && rolls != 1 {
					t.Fatal(err, rolled, rolls)
				}
				if dice[0] != dice[1] {
					if s.Reason != "blocked" || s.Winner != turn.Other() {
						t.Fatal(s)
					}
				} else if s.Turn != turn.Other() || s.Reason != "" || s.count(turn) != 3 {
					t.Fatal(s)
				}
			}
		}
	}
}

func TestАвтоходДоКонцаСерии(t *testing.T) {
	for _, seconds := range []int{10, 15, 20, 30} {
		s := position(map[string]Piece{"A1": WhitePawn, "B2": BlackPawn, "D4": BlackPawn, "F6": BlackPawn, "B8": BlackPawn})
		s.TurnSeconds = seconds
		deadline := s.Deadline
		if err := s.Timeout(deadline.Add(2 * time.Second)); err != nil || s.Board[54] != WhitePawn || s.count(Black) != 1 || s.ForcedFrom != "" || s.White.Timeouts != 1 || s.Turn != Black || s.Deadline != deadline.Add(time.Duration(seconds)*time.Second) {
			t.Fatal(s, err)
		}
	}
}

func TestАвтоходВыбираетИзВсехДопустимыхДействий(t *testing.T) {
	for _, dice := range [][2]int{{1, 2}, {3, 3}, {6, 6}} {
		initial := New(start)
		initial.Dice = dice
		legal := initial.Legal()
		for i, move := range legal {
			got, want := initial, initial
			err := got.timeout(got.Deadline, nil, func(n int) int {
				if n != len(legal) {
					t.Fatal(n, legal)
				}
				return i
			})
			if err != nil {
				t.Fatal(err)
			}
			play(t, &want, move.From, move.To)
			if got.Board != want.Board || got.White.Reserve != want.White.Reserve || got.White.StrikerUsed != want.White.StrikerUsed || got.White.Timeouts != 1 {
				t.Fatal(move, got)
			}
		}
	}
}
