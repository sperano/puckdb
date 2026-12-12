package curiosity

import (
	"fmt"
	"strconv"
	"strings"
)

// FirstOvertimeLossPointSeason is the first season in which a regular-season
// overtime loss earns a standings point (1999-2000). Before it an overtime
// loss is a loss without a point. A shootout loss earns one in every
// season that has shootouts (from 2005-06).
const FirstOvertimeLossPointSeason = 19992000

// Result is a team's result in one game.
type Result string

const (
	// ResultWin is a win, in regulation, overtime or a shootout.
	ResultWin Result = "win"
	// ResultLoss is a loss.
	ResultLoss Result = "loss"
	// ResultTie is a final score level (possible through 2003-04).
	ResultTie Result = "tie"
)

// Decision is how a game was decided: games.period_type of its last period.
type Decision string

const (
	// DecisionRegulation: decided in regulation time.
	DecisionRegulation Decision = "REG"
	// DecisionOvertime: decided in overtime.
	DecisionOvertime Decision = "OT"
	// DecisionShootout: decided in a shootout.
	DecisionShootout Decision = "SO"
)

// teamResult is a team's result given its and its opponent's final score.
func teamResult(own, opponent int) Result {
	switch {
	case own > opponent:
		return ResultWin
	case own < opponent:
		return ResultLoss
	default:
		return ResultTie
	}
}

// earnsPoint reports whether a result earns a standings point: a win or a
// tie, or, in the regular season, an overtime loss from
// FirstOvertimeLossPointSeason and any shootout loss.
func earnsPoint(gameType GameType, season int, result Result, decision Decision) bool {
	switch result {
	case ResultWin, ResultTie:
		return true
	}
	if gameType != RegularSeason {
		return false
	}
	switch decision {
	case DecisionShootout:
		return true
	case DecisionOvertime:
		return season >= FirstOvertimeLossPointSeason
	default:
		return false
	}
}

// clockFieldLen is the length of each of a MM:SS clock's two fields.
const clockFieldLen = 2

// secondsPerMinute converts a clock's minutes.
const secondsPerMinute = 60

// parseClock reads a MM:SS clock (play_events.time_in_period) into seconds;
// anything else is an error.
func parseClock(clock string) (int, error) {
	minutes, seconds, ok := strings.Cut(clock, ":")
	if !ok || !clockField(minutes) || !clockField(seconds) {
		return 0, fmt.Errorf("clock %q is not MM:SS", clock)
	}
	m, err := strconv.Atoi(minutes)
	if err != nil {
		return 0, fmt.Errorf("clock %q is not MM:SS", clock)
	}
	s, err := strconv.Atoi(seconds)
	if err != nil || s >= secondsPerMinute {
		return 0, fmt.Errorf("clock %q is not MM:SS", clock)
	}
	return m*secondsPerMinute + s, nil
}

// clockField reports whether a clock field is exactly two ASCII digits.
func clockField(field string) bool {
	if len(field) != clockFieldLen {
		return false
	}
	for _, c := range []byte(field) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// formatClock writes seconds as MM:SS.
func formatClock(seconds int) string {
	return fmt.Sprintf("%02d:%02d", seconds/secondsPerMinute, seconds%secondsPerMinute)
}
