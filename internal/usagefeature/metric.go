package usagefeature

// coverageStatus applies the coverage requirement to a window: every game
// covered, at least MinCoverageShare of them, or too few.
func coverageStatus(covered, games int) Status {
	switch {
	case games > 0 && covered == games:
		return StatusOK
	case covered > 0 && float64(covered) >= MinCoverageShare*float64(games):
		return StatusPartial
	default:
		return StatusMissing
	}
}

// ratio builds a metric of num/den*scale over covered of games.
func ratio(num, den float64, covered, games int, scale float64) Metric {
	m := Metric{
		Status: coverageStatus(covered, games), Numerator: num, Denominator: den,
		CoveredGames: covered, Games: games,
	}
	if m.Status.Readable() && den == 0 {
		m.Status = StatusNotApplicable
	}
	if m.Status.Readable() {
		m.Value = num / den * scale
	}
	return m
}

// tally accumulates one metric's numerator and denominator over the games
// of a window whose input exists.
type tally struct {
	num, den float64
	covered  int
}

func (t *tally) add(num, den float64) {
	t.num += num
	t.den += den
	t.covered++
}

// observe adds a covered observation; an uncovered one leaves the tally.
func (t *tally) observe(o Observation) {
	if o.Covered {
		t.add(o.Numerator, o.Denominator)
	}
}

func (t tally) metric(games int, scale float64) Metric {
	return ratio(t.num, t.den, t.covered, games, scale)
}
