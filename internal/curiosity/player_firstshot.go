package curiosity

import (
	"sort"
	"time"
)

// Reasons a player's first career shot is not read.
const (
	// ExcludedBeforeCoverage: the player's first game in the game type
	// predates FirstShotSeason.
	ExcludedBeforeCoverage ExclusionReason = "before_coverage"
	// ExcludedNoShotYet: no shot of the player in the play by play.
	ExcludedNoShotYet ExclusionReason = "no_shot_yet"
)

// PlayerFirstShotQuery asks for the first career shots of the players who
// debuted (first game of the game type) in the scope's seasons.
type PlayerFirstShotQuery struct {
	Scope
	// GoalsOnly lists only the players whose first shot was a goal.
	GoalsOnly bool
	Limit     int
}

func (q PlayerFirstShotQuery) normalize() (PlayerFirstShotQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// PlayerFirstShot is one player's first career shot (in the game type).
type PlayerFirstShot struct {
	PlayerID    int64
	Name        string
	DebutGameID int64
	DebutDate   time.Time
	// GamesPlayed counts his games up to and including the shot's.
	GamesPlayed int
	Shot        ShotEvent
}

// PlayerFirstShotAnswer lists first career shots, the earliest first.
type PlayerFirstShotAnswer struct {
	Version string
	// Cutoff is the latest debut read; zero when none.
	Cutoff time.Time
	// Debuts counts the players who debuted in scope; Eligible those whose
	// first shot was read, Goals those whose first shot was a goal.
	Debuts   int
	Eligible int
	Goals    int
	// Excluded counts the other debuts by reason (before_coverage,
	// shots_incomplete: a game up to the shot is not verified,
	// no_shot_yet), sorted by reason.
	Excluded []Exclusion
	Players  []PlayerFirstShot
	Page     Page
}

// debutRow is one debut with what the loader found.
type debutRow struct {
	PlayerFirstShot
	Season int
	// HasShot is false when the play by play has no shot of the player.
	HasShot bool
	// VerifiedGames counts his games up to the shot (or all of them,
	// without one) whose shots are verified.
	VerifiedGames int
}

// classifyDebut returns why a debut is not read, or "".
func classifyDebut(d debutRow) ExclusionReason {
	switch {
	case d.Season < FirstShotSeason:
		return ExcludedBeforeCoverage
	case d.VerifiedGames != d.GamesPlayed:
		return ExcludedShotsIncomplete
	case !d.HasShot:
		return ExcludedNoShotYet
	default:
		return ""
	}
}

// findPlayerFirstShots classifies the debuts and lists the first shots by
// date, game, then player.
func findPlayerFirstShots(q PlayerFirstShotQuery, debuts []debutRow) PlayerFirstShotAnswer {
	a := PlayerFirstShotAnswer{Version: FirstShotsVersion, Debuts: len(debuts)}
	excluded := map[ExclusionReason]int{}
	var listed []PlayerFirstShot
	for _, d := range debuts {
		if d.DebutDate.After(a.Cutoff) {
			a.Cutoff = d.DebutDate
		}
		if reason := classifyDebut(d); reason != "" {
			excluded[reason]++
			continue
		}
		a.Eligible++
		if d.Shot.Goal {
			a.Goals++
		}
		if d.Shot.Goal || !q.GoalsOnly {
			listed = append(listed, d.PlayerFirstShot)
		}
	}
	for reason, n := range excluded {
		a.Excluded = append(a.Excluded, Exclusion{Reason: reason, Games: n})
	}
	sort.Slice(a.Excluded, func(i, j int) bool { return a.Excluded[i].Reason < a.Excluded[j].Reason })
	sort.Slice(listed, func(i, j int) bool {
		x, y := listed[i].Shot, listed[j].Shot
		if !x.Date.Equal(y.Date) {
			return x.Date.Before(y.Date)
		}
		if x.GameID != y.GameID {
			return x.GameID < y.GameID
		}
		return listed[i].PlayerID < listed[j].PlayerID
	})
	a.Page.Total = len(listed)
	a.Players = listed[:min(len(listed), q.Limit)]
	return a
}
