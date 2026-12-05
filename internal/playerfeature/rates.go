package playerfeature

const secondsPerHour = 60 * 60

// PerGame is total per game played over the span; false when the span has
// no game.
func (s Span) PerGame(total int) (float64, bool) {
	if s.GamesPlayed <= 0 {
		return 0, false
	}
	return float64(total) / float64(s.GamesPlayed), true
}

// Per60 is a skater total per 60 minutes on ice; false without time on ice
// (an unknown rate, never zero).
func (l SkaterLine) Per60(total int) (float64, bool) {
	return per60(total, l.TOISeconds)
}

// SavePercentage is saves over shots against; false without a shot.
func (l GoalieLine) SavePercentage() (float64, bool) {
	if l.ShotsAgainst <= 0 {
		return 0, false
	}
	return float64(l.Saves) / float64(l.ShotsAgainst), true
}

// GoalsAgainstAverage is goals against per 60 minutes; false without time
// on ice.
func (l GoalieLine) GoalsAgainstAverage() (float64, bool) {
	return per60(l.GoalsAgainst, l.TOISeconds)
}

func per60(total, toiSeconds int) (float64, bool) {
	if toiSeconds <= 0 {
		return 0, false
	}
	return float64(total) * secondsPerHour / float64(toiSeconds), true
}
