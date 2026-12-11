// Package rotoodds simulates the rest of a Yahoo rotisserie season: every
// team's season-to-date totals, rebuilt from the imported daily rosters and
// box scores under the league's games-played limits, plus, in each joint
// forecast draw (internal/forecast), the lines its daily lineups start for
// the rest of the season, ranked category by category under the exact roto
// rules (points by rank, tied teams sharing the average of their places,
// ratio categories as ratios of summed components at Yahoo's displayed
// precision). It gives each team's distribution of final roto points and
// rank, its expected points per category with the category's leverage,
// its games-limit usage, and coverage; Backtest scores the rank forecasts
// of past cutoffs against a completed season (calibration). It recommends
// nothing and submits nothing.
package rotoodds

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
)

// Errors of rules the simulation cannot apply.
var (
	// ErrUnsupportedFormat means the league is not scored by rotisserie
	// categories (head-to-head, points).
	ErrUnsupportedFormat = errors.New("league is not scored by rotisserie categories")
	// ErrInvalidGamesLimit means the league's games limit is not a
	// positive whole number, a requested one is negative (0 requests no
	// limit), or either times a position's slots overflows int64.
	ErrInvalidGamesLimit = errors.New("invalid games-played limit")
)

// MaxGamesSetting is the Yahoo league setting of the maximum games played
// per position ("Maximum Games Played Per Position" in Yahoo's league
// settings; Yahoo's default for rotisserie hockey is 82).
const MaxGamesSetting = "max_games_played"

// LimitSource says where the games limit comes from.
type LimitSource string

// Limit sources: the league's MaxGamesSetting, the request, or neither (the
// imported settings do not carry it: the season is simulated without one
// and flagged).
const (
	LimitLeague    LimitSource = "league"
	LimitRequested LimitSource = "requested"
	LimitUnstated  LimitSource = "unstated"
)

// GamesLimit is the league's maximum games played per starting slot; zero
// PerSlot means no limit.
type GamesLimit struct {
	PerSlot int
	Source  LimitSource
}

// Rules are the league rules a roto simulation applies.
type Rules struct {
	Season     int
	LeagueID   int
	LeagueKey  string
	RulesHash  string
	Categories []matchupodds.Category
	GamesLimit GamesLimit
	// Starting are the starting positions, whose players' games count.
	Starting []string
	// Limits are the games each starting position may count: PerSlot times
	// its starting slots; nil without a limit.
	Limits map[string]int64
	// Issues are the constraints' non-blocking rule issues.
	Issues []planner.RuleIssue
}

// RulesFor reads the roto rules from a league's planner constraints and
// settings. requested, when set, replaces the league's games limit per
// slot (0: no limit). A league that is not scored by rotisserie categories
// fails with ErrUnsupportedFormat; any other blocking issue with the
// planner's ErrUnsupportedLeague.
func RulesFor(c planner.Constraints, settings map[string]string, requested *int) (Rules, error) {
	if err := c.Err(); err != nil {
		if slices.ContainsFunc(c.Issues, func(i planner.RuleIssue) bool {
			return i.Blocking && i.Rule == planner.RuleScoringType
		}) {
			return Rules{}, fmt.Errorf("%w: %w", ErrUnsupportedFormat, err)
		}
		return Rules{}, err
	}
	if c.Scoring.Objective != draft.ObjectiveSeasonLong {
		return Rules{}, fmt.Errorf("season %d league %s: %w: %s %s scoring",
			c.Season, c.LeagueKey, ErrUnsupportedFormat, c.Scoring.Objective, c.Scoring.Format)
	}
	rules := Rules{Season: c.Season, LeagueID: c.LeagueID, LeagueKey: c.LeagueKey, RulesHash: c.RulesHash}
	for _, issue := range c.Issues {
		if !issue.Blocking {
			rules.Issues = append(rules.Issues, issue)
		}
	}
	var unknown []string
	if rules.Categories, unknown = matchupodds.CategoriesOf(c.Scoring.Stats); len(unknown) > 0 {
		return Rules{}, fmt.Errorf("season %d league %s: %w: no forecast for %v", c.Season, c.LeagueKey, planner.ErrUnsupportedLeague, unknown)
	}
	limit, err := gamesLimitOf(settings, requested)
	if err != nil {
		return Rules{}, fmt.Errorf("season %d league %s: %w", c.Season, c.LeagueKey, err)
	}
	rules.GamesLimit = limit
	slotCounts := map[string]int{}
	for _, slot := range c.StartingSlots {
		if _, seen := slotCounts[slot.Position]; !seen {
			rules.Starting = append(rules.Starting, slot.Position)
		}
		slotCounts[slot.Position] += slot.Count
	}
	if limit.PerSlot > 0 {
		rules.Limits = make(map[string]int64, len(slotCounts))
		for position, count := range slotCounts {
			if count > 0 && int64(limit.PerSlot) > math.MaxInt64/int64(count) {
				return Rules{}, fmt.Errorf("season %d league %s: %w: %d per slot over %d %s slots overflows",
					c.Season, c.LeagueKey, ErrInvalidGamesLimit, limit.PerSlot, count, position)
			}
			rules.Limits[position] = int64(limit.PerSlot) * int64(count)
		}
	}
	return rules, nil
}

func gamesLimitOf(settings map[string]string, requested *int) (GamesLimit, error) {
	if requested != nil {
		if *requested < 0 {
			return GamesLimit{}, fmt.Errorf("%w: requested %d per slot", ErrInvalidGamesLimit, *requested)
		}
		return GamesLimit{PerSlot: *requested, Source: LimitRequested}, nil
	}
	raw, ok := settings[MaxGamesSetting]
	if !ok || raw == "" {
		return GamesLimit{Source: LimitUnstated}, nil
	}
	perSlot, err := strconv.Atoi(raw)
	if err != nil || perSlot <= 0 {
		return GamesLimit{}, fmt.Errorf("%w: %s = %q", ErrInvalidGamesLimit, MaxGamesSetting, raw)
	}
	return GamesLimit{PerSlot: perSlot, Source: LimitLeague}, nil
}

// IsStarting reports whether a roster slot is a starting position.
func (r Rules) IsStarting(slot string) bool {
	return slices.Contains(r.Starting, slot)
}
