package usagealert

import (
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/usagechange"
)

// metricLabels name each metric with its unit, for Reason.
var metricLabels = map[usagechange.MetricName]string{
	usagechange.MetricTOIPerGame:             "TOI (min/game)",
	usagechange.MetricEvenTOIPerGame:         "even-strength TOI (min/game)",
	usagechange.MetricPowerPlayTOIPerGame:    "power-play TOI (min/game)",
	usagechange.MetricShortHandedTOIPerGame:  "short-handed TOI (min/game)",
	usagechange.MetricPowerPlayShare:         "share of the club's power-play time",
	usagechange.MetricShortHandedShare:       "share of the club's short-handed time",
	usagechange.MetricShotsPer60:             "shots per 60",
	usagechange.MetricShotAttemptsPer60:      "shot attempts per 60",
	usagechange.MetricPowerPlayPointsPerGame: "power-play points per game",
	usagechange.MetricStartShare:             "start share of the club's games",
	usagechange.MetricShotsAgainstPer60:      "shots against per 60",
}

// MetricLabel is the metric's readable name with its unit.
func MetricLabel(m usagechange.MetricName) string {
	if label, ok := metricLabels[m]; ok {
		return label
	}
	return string(m)
}

// Reason explains the alert in one sentence: the change with its
// uncertainty, how sustained it is, both windows and the regime break the
// recent window starts at.
func (a Alert) Reason() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s from %.2f to %.2f (%+.2f, 95%% CI %+.2f to %+.2f, z %.1f); ",
		MetricLabel(a.Metric), a.Direction, a.Baseline.Value, a.Recent.Value, a.Delta, a.CILow, a.CIHigh, a.Z)
	fmt.Fprintf(&b, "%d of %d recent games %s the baseline; ", a.SupportingGames, a.GamesWithValue, side(a.Direction))
	fmt.Fprintf(&b, "recent %s vs baseline %s", windowText(a.Recent), windowText(a.Baseline))
	if a.Break != nil {
		b.WriteString("; " + breakText(*a.Break))
	}
	return b.String()
}

func side(d usagechange.Direction) string {
	if d == usagechange.DirectionDown {
		return "below"
	}
	return "above"
}

func windowText(w usagechange.Window) string {
	text := fmt.Sprintf("%d games %s to %s", w.Games, w.FirstGameDate.Format(time.DateOnly), w.LastGameDate.Format(time.DateOnly))
	if w.CoveredGames < w.Games {
		text += fmt.Sprintf(" (%d with the input)", w.CoveredGames)
	}
	return text
}

func breakText(b usagechange.Break) string {
	first := b.FirstGameDate.Format(time.DateOnly)
	if b.Kind == usagechange.BreakClubChange {
		return fmt.Sprintf("recent window starts at a club change (team %d to %d) on %s", b.FromTeamID, b.ToTeamID, first)
	}
	return fmt.Sprintf("recent window starts on %s after %d missed club games", first, b.MissedGames)
}
