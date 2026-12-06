package similarityfeature

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagefeature"
)

type rawFeature struct {
	name         Name
	source       Source
	value        *float64
	coveredGames int
	sampleGames  int
	fixed        bool
}

type rawRow struct {
	row      PlayerSeason
	features []rawFeature
}

func Build(in Input) (Set, error) {
	if in.AsOf.IsZero() {
		return Set{}, fmt.Errorf("similarity features: as-of date is required")
	}
	var rows []rawRow
	for _, season := range in.Seasons {
		built, err := buildSeason(in.AsOf, season)
		if err != nil {
			return Set{}, err
		}
		rows = append(rows, built...)
	}
	slices.SortFunc(rows, compareRawRows)
	return Set{AsOf: dateOnly(in.AsOf), CalculationVersion: CalculationVersion, Rows: normalize(rows)}, nil
}

func buildSeason(asOf time.Time, season Season) ([]rawRow, error) {
	if err := validateSeason(asOf, season); err != nil {
		return nil, err
	}
	players, err := indexPlayers(season.Players)
	if err != nil {
		return nil, fmt.Errorf("similarity features season %d: %w", season.ID, err)
	}
	usageSkaters := seasonSkaterUsage(season.Usage.Skaters)
	usageGoalies := seasonGoalieUsage(season.Usage.Goalies)
	skaterEdge := safeSkaterEdge(asOf, season.SkaterEdge)
	goalieEdge := safeGoalieEdge(asOf, season.GoalieEdge)
	rows := buildSkaters(season, players, usageSkaters, skaterEdge)
	rows = append(rows, buildGoalies(season, players, usageGoalies, goalieEdge)...)
	return rows, nil
}

func validateSeason(asOf time.Time, season Season) error {
	cutoff := dateOnly(season.Cutoff)
	if season.ID <= 0 || cutoff.IsZero() {
		return fmt.Errorf("similarity features: season %d and cutoff are required", season.ID)
	}
	if cutoff.After(dateOnly(asOf)) {
		return fmt.Errorf("similarity features season %d: cutoff %s is after as-of %s",
			season.ID, cutoff.Format(time.DateOnly), dateOnly(asOf).Format(time.DateOnly))
	}
	if season.Production.Season != season.ID || !dateOnly(season.Production.Cutoff).Equal(cutoff) {
		return fmt.Errorf("similarity features season %d: production snapshot does not match its season and cutoff", season.ID)
	}
	if season.Usage.Season != season.ID || !dateOnly(season.Usage.Cutoff).Equal(cutoff) {
		return fmt.Errorf("similarity features season %d: usage snapshot does not match its season and cutoff", season.ID)
	}
	return nil
}

func indexPlayers(players []Player) (map[int64]Player, error) {
	index := make(map[int64]Player, len(players))
	for _, player := range players {
		if _, exists := index[player.ID]; exists {
			return nil, fmt.Errorf("player %d listed twice", player.ID)
		}
		index[player.ID] = player
	}
	return index, nil
}

func compareRawRows(a, b rawRow) int {
	return cmp.Or(cmp.Compare(a.row.Season, b.row.Season),
		cmp.Compare(string(a.row.PositionGroup), string(b.row.PositionGroup)),
		cmp.Compare(a.row.PlayerID, b.row.PlayerID))
}

func dateOnly(value time.Time) time.Time {
	if value.IsZero() {
		return time.Time{}
	}
	year, month, day := value.Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}

func seasonSkaterUsage(lines []usagefeature.SkaterUsage) map[int64]usagefeature.SkaterUsage {
	result := map[int64]usagefeature.SkaterUsage{}
	for _, line := range lines {
		if line.Window == playerfeature.WindowSeason {
			result[line.PlayerID] = line
		}
	}
	return result
}

func seasonGoalieUsage(lines []usagefeature.GoalieUsage) map[int64]usagefeature.GoalieUsage {
	result := map[int64]usagefeature.GoalieUsage{}
	for _, line := range lines {
		if line.Window == playerfeature.WindowSeason {
			result[line.PlayerID] = line
		}
	}
	return result
}
