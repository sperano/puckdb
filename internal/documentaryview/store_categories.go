package documentaryview

import (
	"cmp"
	"slices"

	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const secondsPerHour = 3600

type ratioRule struct {
	numerator   projection.Stat
	denominator projection.Stat
	scale       float64
}

var ratioRules = map[projection.Stat]ratioRule{
	projection.StatGoalsAgainstAvg: {numerator: projection.StatGoalsAgainst, denominator: projection.StatTOISeconds, scale: secondsPerHour},
	projection.StatSavePercentage:  {numerator: projection.StatSaves, denominator: projection.StatShotsAgainst, scale: 1},
}

func turningCategories(rows []sqlcdb.YahooLeagueStatCategory) ([]documentary.Category, []string) {
	result := make([]documentary.Category, 0, len(rows))
	unsupported := []string{}
	for _, row := range rows {
		if !row.Enabled || row.IsOnlyDisplayStat {
			continue
		}
		_, stat, ok := projection.YahooCategoryStat(int(row.StatID))
		if !ok {
			unsupported = append(unsupported, categoryLabel(row))
			continue
		}
		direction := draft.DirectionFromStoredSortOrder(row.SortOrder.Int16, row.SortOrder.Valid)
		if direction == draft.DirectionUnknown {
			unsupported = append(unsupported, categoryLabel(row)+" (missing direction)")
			continue
		}
		category := documentary.Category{ID: row.StatID, Label: categoryLabel(row),
			Direction: string(direction), Component: string(stat)}
		if ratio, ok := ratioRules[stat]; ok {
			category.Component = ""
			category.Numerator, category.Denominator = string(ratio.numerator), string(ratio.denominator)
			category.Scale = ratio.scale
		}
		result = append(result, category)
	}
	slices.SortFunc(result, func(a, b documentary.Category) int { return cmp.Compare(a.ID, b.ID) })
	slices.Sort(unsupported)
	return result, unsupported
}

func categoryLabel(row sqlcdb.YahooLeagueStatCategory) string {
	for _, label := range []string{row.DisplayName, row.Abbr, row.Name} {
		if label != "" {
			return label
		}
	}
	return "unnamed"
}

func productionComponents(row sqlcdb.ListYahooLeagueRosterDailyProductionRow) map[string]float64 {
	return map[string]float64{
		string(projection.StatGamesPlayed): float64(row.SkaterGames + row.GoalieGames),
		string(projection.StatGoals):       float64(row.Goals), string(projection.StatAssists): float64(row.Assists),
		string(projection.StatPoints): float64(row.Points), string(projection.StatPlusMinus): float64(row.PlusMinus),
		string(projection.StatPenaltyMinutes):  float64(row.PenaltyMinutes),
		string(projection.StatPowerPlayPoints): float64(row.PowerPlayPoints),
		string(projection.StatShotsOnGoal):     float64(row.ShotsOnGoal), string(projection.StatHits): float64(row.Hits),
		string(projection.StatBlockedShots): float64(row.BlockedShots),
		string(projection.StatFaceoffsWon):  float64(row.FaceoffsWon), string(projection.StatFaceoffsLost): float64(row.FaceoffsLost),
		string(projection.StatWins): float64(row.Wins), string(projection.StatShutouts): float64(row.Shutouts),
		string(projection.StatGoalsAgainst): float64(row.GoalsAgainst),
		string(projection.StatShotsAgainst): float64(row.ShotsAgainst), string(projection.StatSaves): float64(row.Saves),
		string(projection.StatTOISeconds): float64(row.GoalieTOISeconds),
	}
}
