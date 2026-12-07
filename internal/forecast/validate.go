package forecast

import (
	"errors"
	"fmt"
)

// Errors of an input that would let held-out data into a forecast or make
// its window meaningless.
var (
	ErrWindow        = errors.New("invalid forecast window")
	ErrLeakage       = errors.New("input observed on or after the cutoff")
	ErrPriorMismatch = errors.New("prior projection does not fit the forecast")
)

// validateInput refuses a window that is empty or starts before the cutoff,
// a schedule game outside the window, a played game or box-score row on or
// after the cutoff, duplicated games, and a prior projection of another
// season or made after the cutoff.
func validateInput(input Input) error {
	switch {
	case input.Cutoff.IsZero() || input.From.IsZero() || input.Through.IsZero():
		return fmt.Errorf("%w: cutoff, from and through are required", ErrWindow)
	case input.From.Before(input.Cutoff):
		return fmt.Errorf("%w: from %s is before the cutoff %s", ErrWindow, day(input.From), day(input.Cutoff))
	case input.Through.Before(input.From):
		return fmt.Errorf("%w: through %s is before from %s", ErrWindow, day(input.Through), day(input.From))
	}
	if err := validatePrior(input); err != nil {
		return err
	}
	if err := validateGames(input); err != nil {
		return err
	}
	for _, g := range input.Skaters {
		if !g.Date.Before(input.Cutoff) {
			return fmt.Errorf("%w: skater %d in game %d on %s", ErrLeakage, g.PlayerID, g.GameID, day(g.Date))
		}
	}
	for _, g := range input.Goalies {
		if !g.Date.Before(input.Cutoff) {
			return fmt.Errorf("%w: goalie %d in game %d on %s", ErrLeakage, g.PlayerID, g.GameID, day(g.Date))
		}
	}
	return nil
}

func validatePrior(input Input) error {
	prior := input.Prior
	if len(prior.Players) == 0 {
		return nil
	}
	switch {
	case prior.TargetSeason != input.Season:
		return fmt.Errorf("%w: projection of season %d for season %d", ErrPriorMismatch, prior.TargetSeason, input.Season)
	case prior.AsOf.After(input.Cutoff):
		return fmt.Errorf("%w: projection as of %s is after the cutoff %s", ErrPriorMismatch, day(prior.AsOf), day(input.Cutoff))
	case prior.Config.SeasonGames() <= 0:
		return fmt.Errorf("%w: projection spreads its totals over no games", ErrPriorMismatch)
	}
	return nil
}

func validateGames(input Input) error {
	seen := map[int64]bool{}
	for _, g := range input.Played {
		if !g.Date.Before(input.Cutoff) {
			return fmt.Errorf("%w: played game %d on %s", ErrLeakage, g.ID, day(g.Date))
		}
		if seen[g.ID] {
			return fmt.Errorf("%w: game %d listed twice", ErrWindow, g.ID)
		}
		seen[g.ID] = true
	}
	for _, g := range input.Schedule {
		if g.Date.Before(input.From) || g.Date.After(input.Through) {
			return fmt.Errorf("%w: scheduled game %d on %s is outside the window", ErrWindow, g.ID, day(g.Date))
		}
		if err := validateSides(g); err != nil {
			return err
		}
		if seen[g.ID] {
			return fmt.Errorf("%w: game %d listed twice", ErrWindow, g.ID)
		}
		seen[g.ID] = true
	}
	return nil
}

// validateSides refuses a scheduled game without two distinct clubs: one
// club on both sides would simulate its players twice in one game.
func validateSides(g Game) error {
	if g.HomeTeamID == 0 || g.AwayTeamID == 0 {
		return fmt.Errorf("%w: game %d has no club on a side", ErrWindow, g.ID)
	}
	if g.HomeTeamID == g.AwayTeamID {
		return fmt.Errorf("%w: game %d has club %d on both sides", ErrWindow, g.ID, g.HomeTeamID)
	}
	return nil
}

func day(t interface{ Format(string) string }) string { return t.Format("2006-01-02") }
