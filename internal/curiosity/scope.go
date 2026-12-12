// Package curiosity answers historical hockey curiosity questions with
// evidence: comebacks, streaks, first-shot goals, unusual stat lines and
// milestones (definitions on wiki puckdb/plans/curiosity-question-families.md).
// Every answer names one game type and an inclusive season range, states
// the latest final game it read (Coverage.Cutoff), counts the games it left
// out by reason instead of reading missing data as "nothing happened", and
// lists its results with their source games.
package curiosity

import (
	"errors"
	"fmt"
	"time"
)

// GameType is the game type of a scope; records never mix them.
type GameType string

const (
	// RegularSeason is the regular season (games.game_type regular_season).
	RegularSeason GameType = "regular_season"
	// Playoffs are the playoffs (games.game_type playoffs).
	Playoffs GameType = "playoffs"
)

// GameTypes lists the game types every family accepts.
var GameTypes = []GameType{RegularSeason, Playoffs}

// Season ID bounds: a season ID is the start year times seasonIDYears plus
// the end year (20242025).
const (
	seasonIDYears  = 10000
	firstStartYear = 1917
	lastStartYear  = 2100
)

// Limits on listed results.
const (
	// DefaultLimit is the number of results listed when a query sets none.
	DefaultLimit = 50
	// MaxLimit is the largest number of results one answer lists.
	MaxLimit = 500
)

// ErrInvalidQuery is returned (wrapped) for a query that names an unknown
// game type, a malformed season, a limit out of bounds or any other
// argument a family refuses.
var ErrInvalidQuery = errors.New("invalid curiosity query")

// Scope is the game type and inclusive season range of a question.
type Scope struct {
	GameType GameType
	// FromSeason and ToSeason are full season IDs (20242025), inclusive.
	FromSeason int
	ToSeason   int
}

// Validate refuses an unknown game type, a malformed season ID or a range
// whose first season comes after its last.
func (s Scope) Validate() error {
	if s.GameType != RegularSeason && s.GameType != Playoffs {
		return fmt.Errorf("%w: game type %q is not %q or %q", ErrInvalidQuery, s.GameType, RegularSeason, Playoffs)
	}
	for _, season := range []int{s.FromSeason, s.ToSeason} {
		if !ValidSeason(season) {
			return fmt.Errorf("%w: season %d is not a season ID such as 20242025", ErrInvalidQuery, season)
		}
	}
	if s.FromSeason > s.ToSeason {
		return fmt.Errorf("%w: season range %d-%d is reversed", ErrInvalidQuery, s.FromSeason, s.ToSeason)
	}
	return nil
}

// Seasons lists the scope's season IDs in order.
func (s Scope) Seasons() []int {
	var seasons []int
	for year := s.FromSeason / seasonIDYears; year <= s.ToSeason/seasonIDYears; year++ {
		seasons = append(seasons, SeasonID(year))
	}
	return seasons
}

// ValidSeason reports whether season is a season ID whose end year follows
// its start year, from 1917-18.
func ValidSeason(season int) bool {
	start, end := season/seasonIDYears, season%seasonIDYears
	return start >= firstStartYear && start <= lastStartYear && end == start+1
}

// SeasonID is the season ID of a start year (2024 → 20242025).
func SeasonID(startYear int) int { return startYear*seasonIDYears + startYear + 1 }

// lastSeasonMonth is the last month counted in the season that started the
// previous year (the July rollover).
const lastSeasonMonth = time.June

// CurrentSeason is the season ID today belongs to: from July, the season
// starting that year.
func CurrentSeason(today time.Time) int {
	year := today.Year()
	if today.Month() <= lastSeasonMonth {
		year--
	}
	return SeasonID(year)
}

// normalizeLimit applies DefaultLimit to zero and refuses a limit outside
// 1..MaxLimit.
func normalizeLimit(limit int) (int, error) {
	if limit == 0 {
		return DefaultLimit, nil
	}
	if limit < 0 || limit > MaxLimit {
		return 0, fmt.Errorf("%w: limit %d is outside 1-%d", ErrInvalidQuery, limit, MaxLimit)
	}
	return limit, nil
}
