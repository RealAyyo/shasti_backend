package game

import (
	"encoding/json"
	"math/rand/v2"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"
)

func TestКаждаяПараКубиковИЦветРавновероятны(t *testing.T) {
	var histogram [6][6]int
	colors := map[Color]int{}
	for i := range 256 {
		colors[colorFromByte(byte(i))]++
		if pair, ok := diceFromByte(byte(i)); ok {
			histogram[pair[0]-1][pair[1]-1]++
		}
	}
	for _, row := range histogram {
		for _, count := range row {
			if count != 7 {
				t.Fatal(histogram)
			}
		}
	}
	if colors[White] != 128 || colors[Black] != 128 {
		t.Fatal(colors)
	}
	for range 1000 {
		pair := RollDice()
		c := RandomColor()
		if pair[0] < 1 || pair[1] < 1 || pair[0] > 6 || pair[1] > 6 || c != White && c != Black {
			t.Fatal(pair, c)
		}
	}
}

func TestРейтингПоТаблицеИНикогдаНеОтрицателен(t *testing.T) {
	for gap := 0; gap <= 1000; gap++ {
		for _, lo := range []int{0, 7, 10, 19, 25, 1000} {
			hi := lo + gap
			index := 0
			for _, threshold := range []int{100, 300, 500} {
				if gap >= threshold {
					index++
				}
			}
			lowerWins := []int{25, 30, 35, 40}[index]
			want := [4]int{lowerWins, -min(lo, 50-lowerWins), []int{25, 20, 15, 8}[index], -min(hi, lowerWins)}
			got := [4]int{RatingDelta(lo, hi, true), RatingDelta(lo, hi, false), RatingDelta(hi, lo, true), RatingDelta(hi, lo, false)}
			if got != want {
				t.Fatalf("%d vs %d: %v, want %v", lo, hi, got, want)
			}
		}
	}
}

func TestПартияБезНарушенийИПовторИстории(t *testing.T) {
	runs := 1000
	if raw := os.Getenv("FC_RUNS"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("invalid FC_RUNS %q", raw)
		}
		runs = n
	}
	hits := map[string]int{}
	for seed := range runs {
		rng := rand.New(rand.NewPCG(uint64(seed), 2026))
		s := New(start)
		seen := map[string]bool{}
		captured := map[Color]int{}
		var history []command
		for s.Reason == "" {
			if len(history) > 265 {
				t.Fatalf("seed %d: game did not terminate", seed)
			}
			cmd := command{Time: s.Deadline.Add(-time.Second)}
			before := s
			switch {
			case rng.IntN(18) == 0:
				cmd.Time = s.Deadline
				cmd.TimeoutSeed = rng.Uint64()
				seen["timeout"] = true
			case s.Dice == [2]int{}:
				cmd.Dice = [2]int{1 + rng.IntN(6), 1 + rng.IntN(6)}
				if seed%3 == 0 {
					cmd.Dice[1] = cmd.Dice[0]
				}
			default:
				moves := s.Legal()
				if len(moves) == 0 {
					t.Fatalf("seed %d: no legal moves", seed)
				}
				cmd.Move = moves[rng.IntN(len(moves))]
				if len(history) < 5 || rng.IntN(25) == 0 {
					bot := BotMove(s, 1+seed%3)
					if !slices.Contains(moves, bot) {
						t.Fatalf("seed %d: bot %v not legal: %v", seed, bot, moves)
					}
				}
				if cmd.Move.From == "" {
					seen["spawn"] = true
				}
				if s.ForcedFrom != "" {
					seen["series"] = true
				}
			}
			if err := cmd.apply(&s); err != nil {
				t.Fatalf("seed %d, step %d: %v %v", seed, len(history), cmd, err)
			}
			history = append(history, cmd)
			if cmd.Move.To != "" || cmd.Time == before.Deadline {
				victim := before.Turn.Other()
				losses := pieces(before, victim) - pieces(s, victim)
				if losses < 0 || (cmd.Move.To != "" && losses > 1) {
					t.Fatalf("seed %d: losses %d", seed, losses)
				}
				captured[victim] += losses
				if losses > 0 {
					seen["capture"] = true
				}
			}
			for _, c := range []Color{White, Black} {
				side := s.White
				if c == Black {
					side = s.Black
				}
				if side.Reserve < 0 || pieces(s, c)+side.Reserve+captured[c] != 12 {
					t.Fatalf("seed %d: invalid material %+v", seed, s)
				}
				if side.StrikerUsed {
					seen["striker"] = true
				}
			}
			for i, p := range s.Board {
				if p != "" && i%2 != i/8%2 {
					t.Fatalf("seed %d: invalid square %d", seed, i)
				}
				if p == WhiteKing || p == BlackKing {
					seen["king"] = true
				}
			}
			old := s
			if s.Play(Move{"Z0", "E9"}, cmd.Time) == nil || s != old {
				t.Fatalf("seed %d: invalid move changed game", seed)
			}
		}
		end := s
		s.Lose(White, "resigned")
		if s.Roll([2]int{1, 1}, start) == nil || s.Timeout(s.Deadline) == nil || len(s.Legal()) > 0 || s != end {
			t.Fatalf("seed %d: terminal state changed", seed)
		}

		raw, err := json.Marshal(history)
		if err != nil {
			t.Fatal(err)
		}
		var restored []command
		if err := json.Unmarshal(raw, &restored); err != nil {
			t.Fatal(err)
		}
		replay := New(start)
		for _, step := range restored {
			if err := step.apply(&replay); err != nil {
				t.Fatalf("seed %d: replay %v", seed, err)
			}
		}
		if replay != end {
			t.Fatalf("seed %d: final position differs after replay", seed)
		}
		for k := range seen {
			hits[k]++
		}
		hits["result_"+s.Reason]++
	}
	t.Logf("%d games: %v", runs, hits)
}

type command struct {
	TimeoutSeed uint64
	Time        time.Time
	Dice        [2]int
	Move        Move
}

func (c command) apply(s *State) error {
	if c.Dice != [2]int{} {
		return s.Roll(c.Dice, c.Time)
	}
	if c.Move.To != "" {
		return s.Play(c.Move, c.Time)
	}
	r := rand.New(rand.NewPCG(c.TimeoutSeed, 2026))
	return s.timeout(c.Time, func() [2]int { return [2]int{1 + r.IntN(6), 1 + r.IntN(6)} }, r.IntN)
}

func pieces(s State, c Color) int {
	total := 0
	for _, p := range s.Board {
		if c == White && (p == WhitePawn || p == WhiteKing || p == WhiteStriker) || c == Black && (p == BlackPawn || p == BlackKing || p == BlackStriker) {
			total++
		}
	}
	return total
}

func FuzzНеверноеДействиеНеМеняетПартию(f *testing.F) {
	f.Add("A1", "B2", 1, 2)
	f.Add("", "G1", 3, 3)
	f.Add("E1", "", 0, 6)
	f.Fuzz(func(t *testing.T, from, to string, a, b int) {
		s := New(start)
		before := s
		err := s.Roll([2]int{a, b}, start)
		if a < 1 || b < 1 || a > 6 || b > 6 {
			if err == nil || s != before {
				t.Fatal("bad dice accepted")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		before = s
		move := Move{from, to}
		valid := slices.Contains(s.Legal(), move)
		err = s.Play(move, start)
		if valid != (err == nil) || !valid && s != before {
			t.Fatal(move, err)
		}
	})
}

func BenchmarkRollDice(b *testing.B) {
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			RollDice()
		}
	})
}

func BenchmarkBotMove(b *testing.B) {
	s := New(start)
	if err := s.Roll([2]int{3, 3}, start); err != nil {
		b.Fatal(err)
	}
	for b.Loop() {
		BotMove(s, 3)
	}
}
