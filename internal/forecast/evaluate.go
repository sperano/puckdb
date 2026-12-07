package forecast

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

// Model names of an evaluation besides the baselines: Joint is the
// forecast as configured, NoClubFactor the same without the shared club
// game environment (TeamGameShape zero), which isolates what the dependence
// between teammates does to club totals.
const (
	ModelJoint        = "joint"
	ModelNoClubFactor = "no-club-factor"
)

// Scopes of a metric: one player's window total, or the sum of a club's
// evaluated skaters.
const (
	ScopePlayer = "player"
	ScopeClub   = "club"
)

// DefaultActiveDays is how recently before the cutoff a player must have
// played (dressed, for a goalie) to be evaluated.
const DefaultActiveDays = 14

// evaluationModels lists the scored models in report order.
var evaluationModels = []string{ModelJoint, ModelNoClubFactor, BaselinePace, BaselinePreseason}

// Statistics scored per player and per club.
var (
	skaterEvalStats = []lineStat{
		lineGamesPlayed, lineGoals, lineAssists, linePoints, linePowerPlayPoints, lineShotsOnGoal,
		lineHits, lineBlockedShots, linePenaltyMinutes, lineFaceoffsWon, linePlusMinus,
	}
	goalieEvalStats = []lineStat{
		lineGamesStarted, lineWins, lineShutouts, lineShotsAgainst, lineSaves, lineGoalsAgainst,
	}
	clubEvalStats = []lineStat{lineGoals, linePoints, lineShotsOnGoal}
)

// HoldoutCase is one temporal holdout: a forecast input at a cutoff and the
// box-score rows of its window's games, which only score it.
type HoldoutCase struct {
	Input   Input
	Skaters []SkaterGame
	Goalies []GoalieGame
}

// CaseSummary describes one scored holdout.
type CaseSummary struct {
	Cutoff    time.Time
	From      time.Time
	Through   time.Time
	Coverage  Coverage
	Evaluated int
	Clubs     int
}

// Report is an evaluation over holdouts: every model's metrics per
// statistic and scope, in model, scope and statistic order.
type Report struct {
	Config     Config
	ActiveDays int
	Cases      []CaseSummary
	Metrics    []Metric
}

type scoreKey struct {
	model, scope string
	stat         projection.Stat
}

// Evaluate scores the forecast, its no-club-factor variant and the two
// baselines on every holdout case. Every player who played (dressed, for a
// goalie) within activeDays before a case's cutoff and whose club plays in
// its window is scored on his window totals, zero when he did not play.
func Evaluate(cfg Config, activeDays int, cases []HoldoutCase) (Report, error) {
	if activeDays <= 0 {
		return Report{}, fmt.Errorf("active days must be positive, got %d", activeDays)
	}
	report := Report{Config: cfg, ActiveDays: activeDays}
	scores := map[scoreKey]*score{}
	pit := newSampler(cfg.Seed, pitStream)
	for _, c := range cases {
		summary, err := evaluateCase(cfg, activeDays, c, scores, pit)
		if err != nil {
			return Report{}, fmt.Errorf("holdout at %s: %w", day(c.Input.Cutoff), err)
		}
		report.Cases = append(report.Cases, summary)
	}
	report.Metrics = collectMetrics(scores)
	return report, nil
}

func collectMetrics(scores map[scoreKey]*score) []Metric {
	var metrics []Metric
	scopes := []struct {
		scope string
		stats []lineStat
		extra []projection.Stat
	}{
		{ScopePlayer, append(append([]lineStat{}, skaterEvalStats...), goalieEvalStats...), []projection.Stat{projection.StatSavePercentage}},
		{ScopeClub, clubEvalStats, nil},
	}
	for _, model := range evaluationModels {
		for _, sc := range scopes {
			stats := make([]projection.Stat, 0, len(sc.stats)+len(sc.extra))
			for _, s := range sc.stats {
				stats = append(stats, lineStats[s])
			}
			for _, stat := range append(stats, sc.extra...) {
				if s, ok := scores[scoreKey{model, sc.scope, stat}]; ok {
					metrics = append(metrics, s.metric(model, sc.scope, string(stat)))
				}
			}
		}
	}
	return metrics
}

func (k scoreKey) of(scores map[scoreKey]*score) *score {
	if scores[k] == nil {
		scores[k] = &score{}
	}
	return scores[k]
}
