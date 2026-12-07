package forecast

import (
	"maps"
	"slices"

	"github.com/sperano/puckdb/internal/projection"
)

// scorePlayers scores every model on every evaluated player's statistics,
// and on save percentage for a goalie who faced a shot in the window.
func scorePlayers(draws caseDraws, outcomes windowOutcome, scores map[scoreKey]*score, pit sampler) {
	for j, f := range draws.players {
		outcome := outcomes.players[f.PlayerID]
		stats := skaterEvalStats
		if f.Kind == projection.PlayerKindGoalie {
			stats = goalieEvalStats
		}
		for _, stat := range stats {
			for _, model := range evaluationModels {
				samples := column(draws.models[model][j], stat)
				key := scoreKey{model, ScopePlayer, lineStats[stat]}
				key.of(scores).add(samples, float64(outcome[stat]), pit.uniform())
			}
		}
		if f.Kind == projection.PlayerKindGoalie {
			scoreSavePct(draws, j, outcome, scores, pit)
		}
	}
}

func scoreSavePct(draws caseDraws, j int, outcome Line, scores map[scoreKey]*score, pit sampler) {
	observed, ok := outcome.SavePercentage()
	if !ok {
		return
	}
	for _, model := range evaluationModels {
		var samples []float64
		for _, line := range draws.models[model][j] {
			if v, ok := line.SavePercentage(); ok {
				samples = append(samples, v)
			}
		}
		key := scoreKey{model, ScopePlayer, projection.StatSavePercentage}
		key.of(scores).add(samples, observed, pit.uniform())
	}
}

// scoreClubs scores each model's club totals (the sum of a club's
// evaluated skaters in one draw) against the sum of those skaters' window
// rows with that club, and returns the number of clubs scored.
func scoreClubs(draws caseDraws, outcomes windowOutcome, scores map[scoreKey]*score, pit sampler) int {
	members := map[int64][]int{}
	for j, f := range draws.players {
		if f.Kind == projection.PlayerKindSkater && f.ClubGames > 0 {
			members[f.TeamID] = append(members[f.TeamID], j)
		}
	}
	for _, team := range slices.Sorted(maps.Keys(members)) {
		for _, stat := range clubEvalStats {
			observed := 0.0
			for _, j := range members[team] {
				key := clubPlayer{team: team, player: draws.players[j].PlayerID}
				observed += float64(outcomes.clubs[key][stat])
			}
			for _, model := range evaluationModels {
				samples := clubColumn(draws.models[model], members[team], stat)
				key := scoreKey{model, ScopeClub, lineStats[stat]}
				key.of(scores).add(samples, observed, pit.uniform())
			}
		}
	}
	return len(members)
}

func column(lines []Line, stat lineStat) []float64 {
	values := make([]float64, len(lines))
	for d, line := range lines {
		values[d] = float64(line[stat])
	}
	return values
}

func clubColumn(players [][]Line, members []int, stat lineStat) []float64 {
	values := make([]float64, len(players[members[0]]))
	for _, j := range members {
		for d, line := range players[j] {
			values[d] += float64(line[stat])
		}
	}
	return values
}
