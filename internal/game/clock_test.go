package game

import (
	"testing"
	"time"
)

func TestОкнаБроскаИСерии(t *testing.T) {
	for _, seconds := range []int{10, 20} {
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
