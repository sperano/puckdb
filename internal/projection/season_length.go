package projection

import "fmt"

// SeasonLength is one NHL regular season's games per club: the scheduled
// games of the target season, the games played of a completed history
// season (≈70 in the paused 2019-20, 56 in 2020-21, 82 from 2021-22, 84 from
// 2026-27). nhl-baseline-v8 reads them (Input.SeasonLengths).
type SeasonLength struct {
	Season    int
	ClubGames float64
}

// gamesScale turns a history season's games played into the target
// season's: games × target length / that season's length, so a goalie who
// started 40 of 56 games in 2020-21 counts as 40/56 of the target season.
// Only nhl-baseline-v8 and later scale; a season whose length the input
// lacks counts at its raw games, as every season does in earlier versions.
type gamesScale struct {
	target  float64
	lengths map[int]float64
}

func newGamesScale(cfg Config, input Input) gamesScale {
	scale := gamesScale{target: cfg.MaxGames}
	if !followsSeasonLength(cfg.ModelVersion) {
		return scale
	}
	scale.lengths = make(map[int]float64, len(input.SeasonLengths))
	for _, length := range input.SeasonLengths {
		scale.lengths[length.Season] = length.ClubGames
	}
	return scale
}

// of is the factor a season's games are multiplied by.
func (s gamesScale) of(season int) float64 {
	length, ok := s.lengths[season]
	if !ok {
		return 1
	}
	return s.target / length
}

// withTargetSeasonLength returns cfg with MaxGames set to the target
// season's length when the model follows it and the input has it; otherwise
// cfg keeps its MaxGames (DefaultMaxGames by default), so a snapshot's
// SeasonGames always states the length its totals are a line over.
func withTargetSeasonLength(cfg Config, input Input) Config {
	if !followsSeasonLength(cfg.ModelVersion) {
		return cfg
	}
	for _, length := range input.SeasonLengths {
		if length.Season == input.TargetSeason {
			cfg.MaxGames = length.ClubGames
		}
	}
	return cfg
}

// validateSeasonLengths refuses season lengths a model cannot divide by,
// and two lengths for one season.
func validateSeasonLengths(lengths []SeasonLength) error {
	seen := make(map[int]float64, len(lengths))
	for _, length := range lengths {
		if !finite(length.ClubGames) || length.ClubGames <= 0 {
			return fmt.Errorf("season %d length must be positive and finite, got %v", length.Season, length.ClubGames)
		}
		if previous, ok := seen[length.Season]; ok && previous != length.ClubGames {
			return fmt.Errorf("season %d has conflicting lengths %v and %v", length.Season, previous, length.ClubGames)
		}
		seen[length.Season] = length.ClubGames
	}
	return nil
}
