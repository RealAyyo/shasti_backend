package game

// RatingDelta returns the effective change for a decisive rated game. Compute
// each player's delta from both pre-game ratings: the table is asymmetric.
func RatingDelta(player, opponent int, won bool) int {
	gap := player - opponent
	if gap < 0 {
		gap = -gap
	}

	underdogWin, favoriteWin, underdogLoss := 25, 25, 25
	switch {
	case gap >= 500:
		underdogWin, favoriteWin, underdogLoss = 40, 8, 10
	case gap >= 300:
		underdogWin, favoriteWin, underdogLoss = 35, 15, 15
	case gap >= 100:
		underdogWin, favoriteWin, underdogLoss = 30, 20, 20
	}
	if player < opponent {
		if won {
			return underdogWin
		}
		return -min(player, underdogLoss)
	}
	if won {
		return favoriteWin
	}
	return -min(player, underdogWin)
}
