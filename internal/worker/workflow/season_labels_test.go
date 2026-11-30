package workflow

import (
	"testing"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/stretchr/testify/assert"
)

func TestFormatSeasonRange_NamesSeasonsByLabel(t *testing.T) {
	start, end, single := 2024, 2026, 2026
	tests := []struct {
		name  string
		input model.SeasonsInput
		want  string
	}{
		{name: "single season", input: model.SeasonsInput{StartSeason: &single, EndSeason: &single}, want: "season 2026-27"},
		{name: "closed range", input: model.SeasonsInput{StartSeason: &start, EndSeason: &end}, want: "seasons 2024-25 to 2026-27"},
		{name: "start only", input: model.SeasonsInput{StartSeason: &start}, want: "seasons 2024-25 onward"},
		{name: "end only", input: model.SeasonsInput{EndSeason: &end}, want: "seasons through 2026-27"},
		{name: "unbounded", input: model.SeasonsInput{}, want: "all seasons"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, formatSeasonRange(&tt.input))
		})
	}
}

func TestSeasonLabel_PadsTheEndYear(t *testing.T) {
	assert.Equal(t, "1999-00", seasonLabel(1999))
	assert.Equal(t, "2008-09", seasonLabel(2008))
}

func TestCountNoun_SingularOnlyForOne(t *testing.T) {
	assert.Equal(t, "0 seasons", seasonCount(0))
	assert.Equal(t, "1 season", seasonCount(1))
	assert.Equal(t, "2 seasons", seasonCount(2))
}

func yahooSeasonWithLeagues(startYear int, leagueIDs ...int) YahooSeasonWorkflowInput {
	leagues := make([]config.League, len(leagueIDs))
	for i, id := range leagueIDs {
		leagues[i] = config.League{LeagueID: id}
	}
	return YahooSeasonWorkflowInput{StartYear: startYear, Season: config.Season{Leagues: leagues}}
}

func TestYahooSeasonsSummary_CountsLeaguesOfEverySeason(t *testing.T) {
	tests := []struct {
		name      string
		seasons   []YahooSeasonWorkflowInput
		qualifier string
		want      string
	}{
		{name: "none", qualifier: "Yahoo", want: "0 Yahoo seasons"},
		{name: "one season three leagues", qualifier: "Yahoo",
			seasons: []YahooSeasonWorkflowInput{yahooSeasonWithLeagues(2026, 1, 2, 3)},
			want:    "1 Yahoo season (3 leagues)"},
		{name: "two seasons unqualified",
			seasons: []YahooSeasonWorkflowInput{yahooSeasonWithLeagues(2025, 1), yahooSeasonWithLeagues(2026, 2, 3)},
			want:    "2 seasons (3 leagues)"},
		{name: "one league",
			seasons: []YahooSeasonWorkflowInput{yahooSeasonWithLeagues(2026, 1)},
			want:    "1 season (1 league)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, yahooSeasonsSummary(tt.seasons, tt.qualifier))
		})
	}
}

// The message of the daily current-season CronJob: one Yahoo season with
// three leagues, one started NHL season.
func TestSeasonSyncOutcomeMessage_CurrentSeasonSync(t *testing.T) {
	seasons := []YahooSeasonWorkflowInput{yahooSeasonWithLeagues(2026, 1, 2, 3)}

	got := seasonSyncOutcomeMessage(seasons, 1, seasonYearUnset, "season 2026-27")

	assert.Equal(t, "Completed season 2026-27: 1 Yahoo season (3 leagues), 1 started NHL season.", got)
}

func TestSeasonSyncOutcomeMessage_UpcomingSeasonByLabel(t *testing.T) {
	got := seasonSyncOutcomeMessage(nil, 2, 2027, "seasons 2025-26 onward")

	assert.Equal(t,
		"Completed seasons 2025-26 onward: 0 Yahoo seasons, 2 started NHL seasons, upcoming NHL season 2027-28 rosters.", got)
}

func TestSeasonSyncOutcomeMessage_NoWork(t *testing.T) {
	got := seasonSyncOutcomeMessage(nil, 0, seasonYearUnset, "season 2026-27")

	assert.Equal(t, "No work matched season 2026-27: no configured Yahoo season matches the range"+
		" and no started NHL season matches the range.", got)
}

func TestYahooCompletionMessage_SingleSeasonWithLeagues(t *testing.T) {
	seasons := []YahooSeasonWorkflowInput{yahooSeasonWithLeagues(2026, 1, 2, 3)}

	got := yahooCompletionMessage(seasonSyncFetch, seasons, make([]YahooSeasonSyncResult, 1), "14.7s", "season 2026-27")

	assert.Equal(t, "Fetched Yahoo metadata for 1 season (3 leagues) in 14.7s (season 2026-27).", got)
}

func TestSeasonGroupCompletionMessage_SingularForOneSeason(t *testing.T) {
	cfg := SeasonGroupConfig{GroupLabel: "Fetched"}

	got, ok := cfg.completionMessage(1, "9.2s", core.OriginCounts{})

	assert.True(t, ok)
	assert.Equal(t, "Fetched 1 season in 9.2s.", got)
}

func TestFetchPlayerLogsCompletion_SingularForOneSeason(t *testing.T) {
	assert.Equal(t, "Fetched player logs for 1 season in 2s.", fetchPlayerLogsCompletion(1, "2s", core.OriginCounts{}))
}
