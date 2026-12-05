package usagealert

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/usagefeature"
)

// Compute detects the season's usage changes in series with cfg and turns
// them into a Set: coverage, every compared player's statuses, the ranked
// alerts and the content hash. inputRevision is the revision read with the
// rows. Pure: the same series and cfg give the same Set.
func Compute(series usagefeature.Series, inputRevision int64, cfg usagechange.Config) (Set, error) {
	report, err := usagechange.Detect(series, cfg)
	if err != nil {
		return Set{}, err
	}
	return FromReport(report, series.Games, inputRevision)
}

// FromReport builds a Set from a detection report and the final games it
// was detected over (usagefeature.Series.Games).
func FromReport(r usagechange.Report, games []usagefeature.Game, inputRevision int64) (Set, error) {
	if r.Season <= 0 || r.Cutoff.IsZero() {
		return Set{}, fmt.Errorf("usage alerts: report has no season (%d) or cutoff", r.Season)
	}
	s := Set{
		Season: r.Season, Cutoff: dateOnly(r.Cutoff), CalculationVersion: CalculationVersion,
		FeatureVersion: r.CalculationVersion, DetectionVersion: r.DetectionVersion,
		InputRevision: inputRevision,
		Coverage:      gameCoverage(games),
		Players:       playerStatuses(r.Comparisons),
		Alerts:        rankedAlerts(r.Comparisons),
	}
	s.Coverage.Statuses = statusCounts(r.Comparisons)
	for _, p := range s.Players {
		if p.Role == usagechange.RoleGoalie {
			s.Coverage.Goalies++
		} else {
			s.Coverage.Skaters++
		}
	}
	hash, err := contentHash(s)
	if err != nil {
		return Set{}, err
	}
	s.ContentHash = hash
	return s, nil
}

// gameCoverage counts the final games by input.
func gameCoverage(games []usagefeature.Game) Coverage {
	var c Coverage
	for _, g := range games {
		c.FinalGames++
		if g.ShiftChart {
			c.ShiftChartGames++
		}
		if g.PlayByPlay {
			c.PlayByPlayGames++
		}
		switch g.Logs {
		case usagefeature.LogsImported:
			c.LogsImportedGames++
		case usagefeature.LogsMissing:
			c.LogsMissingGames++
		default:
			c.LogsUnverifiableGames++
		}
		if g.Date.After(c.LatestGameDate) {
			c.LatestGameDate = dateOnly(g.Date)
		}
	}
	return c
}

// playerStatuses groups the comparisons by player and role.
func playerStatuses(comparisons []usagechange.Comparison) []PlayerStatus {
	var out []PlayerStatus
	for _, c := range comparisons {
		if n := len(out); n == 0 || out[n-1].PlayerID != c.PlayerID || out[n-1].Role != c.Role {
			out = append(out, PlayerStatus{
				PlayerID: c.PlayerID, Role: c.Role, TeamID: c.TeamID,
				Metrics: map[usagechange.MetricName]usagechange.Status{},
			})
		}
		out[len(out)-1].Metrics[c.Metric] = c.Status
	}
	slices.SortStableFunc(out, func(a, b PlayerStatus) int {
		return cmp.Or(cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.Role, b.Role))
	})
	return out
}

func statusCounts(comparisons []usagechange.Comparison) []StatusCount {
	type key struct {
		metric usagechange.MetricName
		status usagechange.Status
	}
	counts := map[key]int{}
	for _, c := range comparisons {
		counts[key{c.Metric, c.Status}]++
	}
	out := make([]StatusCount, 0, len(counts))
	for k, n := range counts {
		out = append(out, StatusCount{Metric: k.metric, Status: k.status, Count: n})
	}
	slices.SortFunc(out, func(a, b StatusCount) int {
		return cmp.Or(cmp.Compare(a.Metric, b.Metric), cmp.Compare(a.Status, b.Status))
	})
	return out
}

// rankedAlerts keeps the changes, ranks them (usage first, then |Z|, then
// player, role and metric) and dates their expiry.
func rankedAlerts(comparisons []usagechange.Comparison) []Alert {
	var out []Alert
	for _, c := range comparisons {
		if c.Status != usagechange.StatusChange {
			continue
		}
		expires := dateOnly(c.Recent.LastGameDate).AddDate(0, 0, AlertLifetimeDays)
		out = append(out, Alert{Comparison: c, ExpiresOn: expires})
	}
	slices.SortFunc(out, func(a, b Alert) int {
		return cmp.Or(
			cmp.Compare(categoryOrder(a.Category), categoryOrder(b.Category)),
			cmp.Compare(math.Abs(b.Z), math.Abs(a.Z)),
			cmp.Compare(a.PlayerID, b.PlayerID),
			cmp.Compare(a.Role, b.Role),
			cmp.Compare(a.Metric, b.Metric),
		)
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// categoryOrder ranks observed usage before production: a deployment
// change is the radar's signal, a production streak its context.
func categoryOrder(c usagechange.Category) int {
	if c == usagechange.CategoryUsage {
		return 0
	}
	return 1
}
