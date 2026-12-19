package game

import "crypto/rand"

func RollDice() [2]int {
	var input [1]byte
	for {
		rand.Read(input[:])
		if pair, ok := diceFromByte(input[0]); ok {
			return pair
		}
	}
}

// Reject the four remaining byte values so each ordered pair has exactly
// seven encodings. Each die is uniform and independent of the other.
func diceFromByte(b byte) ([2]int, bool) {
	if b >= 7*36 {
		return [2]int{}, false
	}
	return [2]int{1 + int(b)%6, 1 + int(b)/6%6}, true
}

func RandomColor() Color {
	var input [1]byte
	rand.Read(input[:])
	return colorFromByte(input[0])
}

func colorFromByte(b byte) Color {
	if b%2 == 0 {
		return White
	}
	return Black
}
