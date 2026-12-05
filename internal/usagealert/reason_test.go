package usagealert

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/usagechange"
)

func reasonAlert() Alert {
	return Alert{Comparison: usagechange.Comparison{
		Metric: usagechange.MetricPowerPlayShare, Direction: usagechange.DirectionUp,
		Baseline: usagechange.Window{Games: 30, CoveredGames: 30, FirstGameDate: day(1), LastGameDate: day(30), Value: 0.28},
		Recent:   usagechange.Window{Games: 15, CoveredGames: 13, FirstGameDate: day(1), LastGameDate: day(15), Value: 0.77},
		Delta:    0.49, CILow: 0.41, CIHigh: 0.57, Z: 12.04, SupportingGames: 12, GamesWithValue: 13,
	}}
}

func TestReason_StatesTheChangeItsUncertaintyAndWindows(t *testing.T) {
	assert.Equal(t,
		"share of the club's power-play time up from 0.28 to 0.77 (+0.49, 95% CI +0.41 to +0.57, z 12.0); "+
			"12 of 13 recent games above the baseline; "+
			"recent 15 games 2026-10-01 to 2026-10-15 (13 with the input) vs baseline 30 games 2026-10-01 to 2026-10-30",
		reasonAlert().Reason())
}

func TestReason_NamesTheRegimeBreak(t *testing.T) {
	absence := reasonAlert()
	absence.Direction = usagechange.DirectionDown
	absence.Break = &usagechange.Break{Kind: usagechange.BreakAbsence, FirstGameDate: day(4), MissedGames: 5, FromTeamID: 8, ToTeamID: 8}
	assert.Contains(t, absence.Reason(), "recent games below the baseline")
	assert.Contains(t, absence.Reason(), "; recent window starts on 2026-10-04 after 5 missed club games")

	trade := reasonAlert()
	trade.Break = &usagechange.Break{Kind: usagechange.BreakClubChange, FirstGameDate: day(6), FromTeamID: 8, ToTeamID: 10}
	assert.Contains(t, trade.Reason(), "; recent window starts at a club change (team 8 to 10) on 2026-10-06")
}

func TestMetricLabel_FallsBackToTheName(t *testing.T) {
	assert.Equal(t, "TOI (min/game)", MetricLabel(usagechange.MetricTOIPerGame))
	assert.Equal(t, "future_metric", MetricLabel("future_metric"))
}
