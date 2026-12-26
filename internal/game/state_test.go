package game

import (
	"slices"
	"testing"
	"time"
)

var start = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

func position(pieces map[string]Piece) State {
	s := New(start)
	s.Board = [64]Piece{}
	for cell, piece := range pieces {
		s.Board[int(cell[0]-'A')+8*int(cell[1]-'1')] = piece
	}
	return s
}

func roll(t *testing.T, s *State, a, b int) {
	t.Helper()
	if err := s.Roll([2]int{a, b}, start); err != nil {
		t.Fatal(err)
	}
}

func play(t *testing.T, s *State, from, to string) {
	t.Helper()
	if err := s.Play(Move{from, to}, s.Deadline.Add(-time.Second)); err != nil {
		t.Fatalf("%s → %s: %v, legal %v", from, to, err, s.Legal())
	}
}

func expectMoves(t *testing.T, s State, expected ...Move) {
	t.Helper()
	actual := s.Legal()
	if len(actual) != len(expected) {
		t.Fatalf("legal %v, want %v", actual, expected)
	}
	for _, m := range expected {
		if !slices.Contains(actual, m) {
			t.Fatalf("missing %v in %v", m, actual)
		}
	}
}

func TestНачальнаяРасстановкаИОдинБросок(t *testing.T) {
	s := New(start)
	want := [64]Piece{
		0: WhitePawn, 2: WhitePawn, 4: WhitePawn, 9: WhitePawn, 11: WhitePawn,
		50: BlackPawn, 52: BlackPawn, 57: BlackPawn, 59: BlackPawn, 61: BlackPawn,
	}
	if s.Board != want || s.Turn != White || s.White != (Side{Reserve: 7}) || s.White != s.Black || s.MoveNumber != 1 || s.Deadline != start.Add(30*time.Second) {
		t.Fatal(s)
	}
	expectMoves(t, s)
	before := s
	if s.Play(Move{"D2", "E3"}, start) == nil || s.Roll([2]int{0, 6}, start) == nil || s.Roll([2]int{1, 7}, start) == nil || s != before {
		t.Fatal("accepted invalid command")
	}
	roll(t, &s, 2, 5)
	expectMoves(t, s, Move{"E1", "F2"}, Move{"B2", "A3"}, Move{"B2", "C3"}, Move{"D2", "C3"}, Move{"D2", "E3"})
	before = s
	if s.Roll([2]int{3, 3}, start) == nil || s.Play(Move{"D2", "E3"}, s.Deadline) == nil || s.Timeout(s.Deadline.Add(-time.Nanosecond)) == nil || s != before {
		t.Fatal("invalid command changed state")
	}
	play(t, &s, "D2", "E3")
	if s.MoveNumber != 2 || s.Turn != Black || s.Dice != [2]int{} || s.Deadline != start.Add(59*time.Second+650*time.Millisecond) {
		t.Fatal(s)
	}
}

func TestПешкаШагаетНазадТолькоКогдаОдна(t *testing.T) {
	s := position(map[string]Piece{"D4": WhitePawn, "B8": BlackPawn})
	roll(t, &s, 1, 2)
	expectMoves(t, s, Move{"D4", "C5"}, Move{"D4", "E5"}, Move{"D4", "C3"}, Move{"D4", "E3"})
	s.Board[0] = WhiteStriker
	if slices.Contains(s.Legal(), Move{"D4", "C3"}) || slices.Contains(s.Legal(), Move{"D4", "E3"}) {
		t.Fatal(s.Legal())
	}
}

func TestВзятиеОбязательноСерияТойЖеФигурой(t *testing.T) {
	s := position(map[string]Piece{"A1": WhiteStriker, "C3": WhitePawn, "D4": BlackPawn, "F4": BlackPawn, "H6": WhitePawn, "G7": BlackPawn})
	roll(t, &s, 6, 6)
	expectMoves(t, s, Move{"C3", "E5"}, Move{"H6", "F8"})
	deadline := s.Deadline
	play(t, &s, "C3", "E5")
	expectMoves(t, s, Move{"E5", "G3"})
	if s.ForcedFrom != "E5" || s.Deadline != deadline.Add(3*time.Second) || s.MoveNumber != 1 || s.Dice != [2]int{6, 6} {
		t.Fatal(s)
	}
	play(t, &s, "E5", "G3")
	if s.Turn != Black || s.ForcedFrom != "" || s.MoveNumber != 2 || s.Board[27] != "" || s.Board[29] != "" {
		t.Fatal(s)
	}
}

func TestПревращениеВДамкуИПриоритетПоследнейФигуры(t *testing.T) {
	s := position(map[string]Piece{"B6": WhitePawn, "C7": BlackPawn, "F6": BlackPawn})
	s.MoveNumber = 120
	roll(t, &s, 3, 3)
	play(t, &s, "B6", "D8")
	if s.Board[59] != WhiteKing || s.Reason != "" {
		t.Fatal(s)
	}
	expectMoves(t, s, Move{"D8", "G5"})
	play(t, &s, "D8", "G5")
	if s.Reason != "elimination" || s.Winner != White || s.Board[38] != WhiteKing {
		t.Fatal(s)
	}

}

func TestПревращениеШагомЗавершаетХод(t *testing.T) {
	s := position(map[string]Piece{"D4": WhitePawn, "B2": BlackPawn, "E3": WhitePawn})
	s.Turn = Black
	roll(t, &s, 1, 2)
	play(t, &s, "B2", "C1")
	if s.Board[2] != BlackKing || s.Turn != White {
		t.Fatal(s)
	}
}

func TestДамкаНеПерепрыгиваетПрепятствия(t *testing.T) {
	s := position(map[string]Piece{"D4": WhiteKing, "H8": BlackPawn})
	roll(t, &s, 1, 2)
	expectMoves(t, s, Move{"D4", "B2"}, Move{"D4", "C3"}, Move{"D4", "E5"}, Move{"D4", "F6"}, Move{"D4", "C5"}, Move{"D4", "B6"}, Move{"D4", "E3"}, Move{"D4", "F2"})
	s = position(map[string]Piece{"D4": WhiteKing, "E5": WhitePawn, "F6": BlackPawn, "G7": BlackPawn, "C5": BlackPawn, "B6": BlackPawn})
	roll(t, &s, 5, 6)
	for _, m := range s.Legal() {
		if m.From == "D4" && m.To[1] > '4' {
			t.Fatal(m)
		}
	}
}

func TestДублиВыходИБлокировка(t *testing.T) {
	blocked := position(map[string]Piece{"A1": WhitePawn, "C1": WhitePawn, "B2": BlackPawn, "D2": BlackPawn, "A3": BlackPawn, "C3": BlackPawn, "E3": BlackPawn})
	s := blocked
	roll(t, &s, 2, 5)
	if s.Reason != "blocked" || s.Winner != Black {
		t.Fatal(s)
	}
	for i := 1; i <= 6; i++ {
		s = blocked
		roll(t, &s, i, i)
		expectMoves(t, s, Move{"", "E1"}, Move{"", "G1"})
		play(t, &s, "", "E1")
		want := WhitePawn
		if i == 3 {
			want = WhiteStriker
		}
		if s.White.Reserve != 6 || s.White.StrikerUsed != (i == 3) || s.Board[4] != want || s.Turn != Black {
			t.Fatal(s)
		}
	}
	s = blocked
	s.White.Reserve = 0
	roll(t, &s, 6, 6)
	if s.Reason != "blocked" {
		t.Fatal(s)
	}
	s = blocked
	s.White.StrikerUsed = true
	roll(t, &s, 3, 3)
	play(t, &s, "", "E1")
	if s.Board[4] != WhitePawn {
		t.Fatal(s)
	}

	s = position(map[string]Piece{"A1": WhitePawn, "E1": BlackKing})
	roll(t, &s, 6, 6)
	if slices.Contains(s.Legal(), Move{"", "A1"}) {
		t.Fatal(s.Legal())
	}
	play(t, &s, "", "E1")
	if s.Board[4] != WhitePawn || s.White.Reserve != 6 || s.Winner != White {
		t.Fatal(s)
	}
}

func TestStrikerБьетПоЖеланиюИБезСерии(t *testing.T) {
	s := position(map[string]Piece{"A3": WhitePawn, "C3": WhiteStriker, "E3": BlackPawn, "G3": BlackKing})
	roll(t, &s, 1, 2)
	expectMoves(t, s, Move{"A3", "B4"}, Move{"C3", "E3"}, Move{"C3", "C1"}, Move{"C3", "C5"})
	play(t, &s, "C3", "E3")
	if s.Turn != Black || s.Board[20] != WhiteStriker {
		t.Fatal(s)
	}
}

func TestТаймаутСохраняетВзятияИУчитываетсяРаздельно(t *testing.T) {
	s := position(map[string]Piece{"C3": WhitePawn, "D4": BlackPawn, "F4": BlackPawn, "B8": BlackPawn})
	s.White.Timeouts = 1
	roll(t, &s, 1, 2)
	play(t, &s, "C3", "E5")
	deadline := s.Deadline
	if err := s.Timeout(deadline.Add(2 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if s.Board[27] != "" || s.Board[36] != "" || s.Board[29] != "" || s.Board[22] != WhitePawn || s.ForcedFrom != "" || s.Turn != Black || s.White.Timeouts != 2 || s.Deadline != deadline.Add(30*time.Second) {
		t.Fatal(s)
	}
	roll(t, &s, 4, 5)
	if err := s.Timeout(s.Deadline); err != nil {
		t.Fatal(err)
	}
	if s.Black.Timeouts != 1 || s.White.Timeouts != 2 {
		t.Fatal(s)
	}
	roll(t, &s, 1, 2)
	completed := s
	play(t, &completed, "G3", "H4")
	if completed.White.Timeouts != 0 || completed.Black.Timeouts != 1 {
		t.Fatal(completed)
	}
	if err := s.Timeout(s.Deadline); err != nil || s.Winner != Black || s.Reason != "timeout" {
		t.Fatal(s, err)
	}
}

func TestЛимитПоФигурамБезРезерва(t *testing.T) {
	s := position(map[string]Piece{"B6": WhitePawn, "C7": BlackPawn, "F6": BlackPawn, "B8": BlackPawn})
	s.MoveNumber = 120
	s.White.Reserve = 0
	roll(t, &s, 1, 2)
	play(t, &s, "B6", "D8")
	play(t, &s, "D8", "G5")
	if s.Reason != "move_limit" || s.Winner != "" || s.MoveNumber != 120 {
		t.Fatal(s)
	}

	s = New(start)
	s.MoveNumber = 120
	s.Board[57] = ""
	if err := s.Timeout(s.Deadline); err != nil || s.Winner != White || s.Reason != "move_limit" {
		t.Fatal(s, err)
	}
}
