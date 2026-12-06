package similarity

import (
	"cmp"
	"slices"
)

func summarizeFollowups(neighbors []Neighbor, rows []Followup) []CohortFollowup {
	horizons := uniqueHorizons(rows)
	result := make([]CohortFollowup, 0, len(horizons))
	for _, horizon := range horizons {
		result = append(result, summarizeHorizon(neighbors, rows, horizon))
	}
	return result
}

func uniqueHorizons(rows []Followup) []int {
	seen := map[int]bool{}
	for _, row := range rows {
		if row.Horizon > 0 {
			seen[row.Horizon] = true
		}
	}
	horizons := make([]int, 0, len(seen))
	for horizon := range seen {
		horizons = append(horizons, horizon)
	}
	slices.Sort(horizons)
	return horizons
}

func summarizeHorizon(neighbors []Neighbor, rows []Followup, horizon int) CohortFollowup {
	byPlayerSeason := map[[2]int64]Followup{}
	for _, row := range rows {
		if row.Horizon == horizon {
			byPlayerSeason[[2]int64{row.PlayerID, int64(row.Season)}] = row
		}
	}
	result := CohortFollowup{Horizon: horizon}
	var games, seasons []int
	for _, neighbor := range neighbors {
		row, ok := byPlayerSeason[[2]int64{neighbor.PlayerID, int64(neighbor.Season)}]
		if !ok || row.Status == FollowupUnavailable {
			result.Unavailable++
		} else if row.Status == FollowupCensored {
			result.Censored++
		} else {
			result.Observed++
			games = append(games, row.Games)
			seasons = append(seasons, row.Seasons)
		}
	}
	result.Games, result.Seasons = distribution(games), distribution(seasons)
	return result
}

func distribution(values []int) Distribution {
	if len(values) == 0 {
		return Distribution{}
	}
	slices.Sort(values)
	return Distribution{Minimum: values[0], P25: percentile(values, 25), Median: percentile(values, 50),
		P75: percentile(values, 75), Maximum: values[len(values)-1]}
}

func percentile(values []int, percent int) int {
	index := (percent*len(values) + 99) / 100
	return values[cmp.Or(index-1, 0)]
}
