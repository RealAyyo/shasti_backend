package game

import (
	"math/rand/v2"
	"testing"
	"time"
)

func TestВсеРасстановкиИЧасы(t *testing.T) {
	names := []string{"classic", "attack", "fortress"}
	cells := [][]string{{"A1", "C1", "E1", "B2", "D2"}, {"C1", "E1", "B2", "D2", "F2"}, {"A1", "C1", "E1", "G1", "D2"}}
	rng := rand.New(rand.NewPCG(45, 99))
	var counts [3][3][3]int
	for range 1000 {
		i, j, k := rng.IntN(3), rng.IntN(3), rng.IntN(3)
		counts[i][j][k]++
		s := NewPreparation(start, []int{20, 30, 10}[k])
		before := s
		if !s.Preparing || s.Board != [64]Piece{} || s.MoveNumber != 1 || s.Dice != [2]int{} || s.Deadline != start.Add(15*time.Second) || len(s.Legal()) != 0 {
			t.Fatal(s)
		}
		if s.Roll([2]int{1, 1}, start) == nil || s.Play(Move{"A1", "B2"}, start) == nil || s.Timeout(s.Deadline) == nil || s.Reveal("unknown", "classic", start) == nil || s != before {
			t.Fatal("действие изменило подготовку")
		}
		now := start.Add(time.Duration(rng.IntN(17000)) * time.Millisecond)
		if err := s.Reveal(names[i], names[j], now); err != nil {
			t.Fatal(err)
		}
		var want [64]Piece
		for _, cell := range cells[i] {
			want[int(cell[0]-'A')+8*int(cell[1]-'1')] = WhitePawn
		}
		for _, cell := range cells[j] {
			want[int('H'-cell[0])+8*int('8'-cell[1])] = BlackPawn
		}
		seconds := []int{20, 30, 10}[k]
		if s.Board != want || s.Preparing || s.Turn != White || s.White != (Side{Reserve: 7}) || s.White != s.Black || s.MoveNumber != 1 || s.Dice != [2]int{} || s.Deadline != now.Add(time.Duration(seconds)*time.Second) {
			t.Fatal(i, j, k, s)
		}
		open := s
		if s.Reveal("classic", "classic", now) == nil || s != open {
			t.Fatal("повтор раскрытия")
		}
	}
	for _, row := range counts {
		for _, pair := range row {
			for _, n := range pair {
				if n == 0 {
					t.Fatal(counts)
				}
			}
		}
	}
	t.Log(counts)
}

func TestПропущенныеРасстановки(t *testing.T) {
	s := NewPreparation(start, 20)
	if err := s.Reveal("", "", s.Deadline); err != nil {
		t.Fatal(err)
	}
	want := [64]Piece{0: WhitePawn, 2: WhitePawn, 4: WhitePawn, 9: WhitePawn, 11: WhitePawn,
		52: BlackPawn, 54: BlackPawn, 59: BlackPawn, 61: BlackPawn, 63: BlackPawn}
	if s.Board != want {
		t.Fatal(s.Board)
	}
}
