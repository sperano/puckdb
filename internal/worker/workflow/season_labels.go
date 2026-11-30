package workflow

import (
	"fmt"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/graph/model"
)

// seasonLabel names the NHL season starting in startYear by its label
// ("2026-27"), never by the bare start year, which reads as a calendar year.
func seasonLabel(startYear int) string {
	return nhl.SeasonInfo{ID: nhl.NewSeason(startYear)}.Label()
}

// formatSeasonRange names the inclusive start-year range a season sync
// selected by season labels: "season 2026-27", "seasons 2024-25 to 2026-27",
// "seasons 2024-25 onward", "seasons through 2026-27" or "all seasons".
func formatSeasonRange(input *model.SeasonsInput) string {
	switch {
	case input.StartSeason != nil && input.EndSeason != nil && *input.StartSeason == *input.EndSeason:
		return "season " + seasonLabel(*input.StartSeason)
	case input.StartSeason != nil && input.EndSeason != nil:
		return fmt.Sprintf("seasons %s to %s", seasonLabel(*input.StartSeason), seasonLabel(*input.EndSeason))
	case input.StartSeason != nil:
		return fmt.Sprintf("seasons %s onward", seasonLabel(*input.StartSeason))
	case input.EndSeason != nil:
		return "seasons through " + seasonLabel(*input.EndSeason)
	default:
		return "all seasons"
	}
}

// countNoun is n followed by the singular noun when n is 1, else the plural.
func countNoun(n int, singular, plural string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, singular)
	}
	return fmt.Sprintf("%d %s", n, plural)
}

// seasonCount is "1 season" or "<n> seasons".
func seasonCount(n int) string {
	return countNoun(n, "season", "seasons")
}

// yahooSeasonsSummary counts the selected Yahoo seasons and, when there is
// any, their configured leagues: "1 Yahoo season (3 leagues)" with qualifier
// "Yahoo", "2 seasons (4 leagues)" with none. A Yahoo season is one game key,
// so a season child covers every league configured for it.
func yahooSeasonsSummary(seasons []YahooSeasonWorkflowInput, qualifier string) string {
	singular, plural := "season", "seasons"
	if qualifier != "" {
		singular, plural = qualifier+" "+singular, qualifier+" "+plural
	}
	summary := countNoun(len(seasons), singular, plural)
	if len(seasons) == 0 {
		return summary
	}
	leagues := 0
	for _, season := range seasons {
		leagues += len(season.Season.Leagues)
	}
	return fmt.Sprintf("%s (%s)", summary, countNoun(leagues, "league", "leagues"))
}
