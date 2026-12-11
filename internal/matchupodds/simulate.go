package matchupodds

import (
	"errors"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
)

// ErrInvalidInput means the simulation input is unusable.
var ErrInvalidInput = errors.New("invalid matchup input")

// SwingableMaxLikelihood is the swing threshold: a category is still in
// play (swingable) while its most likely result (win, tie or loss) has at
// most this probability, so another result has at least the rest.
const SwingableMaxLikelihood = 0.8

// Start is one lineup start of the rest of the week: a player in a starting
// slot on a day his club plays GameID.
type Start struct {
	Date          time.Time
	YahooPlayerID int
	NHLPlayerID   int64
	Kind          projection.PlayerKind
	GameID        int64
}

// Team is one side of the matchup: its week-to-date totals and the starts
// its lineups make from the cutoff to the week's end.
type Team struct {
	TeamID  int
	Current Totals
	Starts  []Start
}

// Input is everything Simulate reads: the rules, the two teams (Teams[0] is
// the team the odds are for) and the forecast's per-game draws of every
// starter by NHL ID (forecast.SimulateGames), each game holding Draws draws.
type Input struct {
	Rules Rules
	Teams [2]Team
	Draws int
	Games map[int64]forecast.PlayerGameDraws
}

// Distribution summarizes a team's final value of one category over the
// draws in which it is defined.
type Distribution struct {
	Mean float64
	P10  float64
	P50  float64
	P90  float64
}

// Side is one team's view of a category: its week-to-date value and the
// distribution of its final value; Undefined counts the draws whose ratio
// has no denominator.
type Side struct {
	Current        float64
	CurrentDefined bool
	Final          Distribution
	Undefined      int
}

// CategoryOdds are one category's probabilities for Teams[0].
type CategoryOdds struct {
	Category Category
	Sides    [2]Side
	Win      float64
	Tie      float64
	Loss     float64
	// Swingable is true while no result of the category is more likely
	// than SwingableMaxLikelihood.
	Swingable bool
	// MinimumUnknown marks a goalie category of a league whose goalie
	// minimum is not stated: it is compared without one.
	MinimumUnknown bool
}

// GoalieGames is one team's goalie appearances: so far, in the forecast,
// and the share of draws ending below the league's minimum.
type GoalieGames struct {
	Current      int64
	Final        Distribution
	BelowMinimum float64
}

// TeamCoverage counts a team's starts and the starts the forecast has no
// draws for (an unforecast player, or a game his forecast club does not
// play), which count as nothing.
type TeamCoverage struct {
	Starts           int
	UnforecastStarts []Start
}

// Odds is the simulated week for Teams[0]: per-category and overall win,
// tie and loss probabilities, the distribution of categories won and lost,
// and each team's goalie appearances.
type Odds struct {
	Draws          int
	Categories     []CategoryOdds
	Win, Tie, Loss float64
	// CategoriesWon[k] and CategoriesLost[k] are the probabilities that
	// Teams[0] wins (loses) exactly k categories.
	CategoriesWon  []float64
	CategoriesLost []float64
	ExpectedWon    float64
	ExpectedLost   float64
	Goalies        [2]GoalieGames
	Coverage       [2]TeamCoverage
}

// Simulate plays the rest of the week in each draw: every start adds its
// player's line of that game in the draw to his team's week-to-date totals,
// then the teams are compared category by category. The same input always
// gives the same odds.
func Simulate(in Input) (Odds, error) {
	odds, _, err := simulate(in, false)
	return odds, err
}

// simulate plays the week; with record it also returns each draw's
// results, to pair two inputs sharing the same draws.
func simulate(in Input, record bool) (Odds, *drawResults, error) {
	if err := validate(in); err != nil {
		return Odds{}, nil, err
	}
	odds := Odds{Draws: in.Draws}
	var sources [2][]startSource
	for t, team := range in.Teams {
		sources[t], odds.Coverage[t] = resolveStarts(team, in.Games)
	}
	acc := newAccumulator(in.Rules, in.Draws)
	if record {
		acc.record = newDrawResults(len(in.Rules.Categories), in.Draws)
	}
	for d := range in.Draws {
		var totals [2]Totals
		for t, team := range in.Teams {
			totals[t] = team.Current
			for _, s := range sources[t] {
				totals[t].Add(TotalsOf(s.kind, s.lines[d]))
			}
		}
		acc.add(in.Rules, totals)
	}
	acc.finish(in, &odds)
	return odds, acc.record, nil
}

func validate(in Input) error {
	switch {
	case in.Draws <= 0:
		return fmt.Errorf("%w: %d draws", ErrInvalidInput, in.Draws)
	case len(in.Rules.Categories) == 0:
		return fmt.Errorf("%w: no scoring category", ErrInvalidInput)
	case in.Teams[0].TeamID == in.Teams[1].TeamID:
		return fmt.Errorf("%w: team %d plays itself", ErrInvalidInput, in.Teams[0].TeamID)
	}
	for id, draws := range in.Games {
		for g, lines := range draws.Lines {
			if len(lines) != in.Draws {
				return fmt.Errorf("%w: player %d has %d draws of game %d, want %d", ErrInvalidInput, id, len(lines), draws.GameIDs[g], in.Draws)
			}
		}
	}
	return nil
}

// startSource is a resolved start: the player's lines of the started game
// over the draws.
type startSource struct {
	kind  projection.PlayerKind
	lines []forecast.Line
}

func resolveStarts(team Team, games map[int64]forecast.PlayerGameDraws) ([]startSource, TeamCoverage) {
	coverage := TeamCoverage{Starts: len(team.Starts)}
	var sources []startSource
	for _, start := range team.Starts {
		lines, ok := games[start.NHLPlayerID].Game(start.GameID)
		if !ok {
			coverage.UnforecastStarts = append(coverage.UnforecastStarts, start)
			continue
		}
		sources = append(sources, startSource{kind: start.Kind, lines: lines})
	}
	return sources, coverage
}
