package matchupodds

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden report")

// renderFixture is a report of a week with one day left: Away leads goals
// and Home has two starts left, one a skater the forecast lacks.
// Fixture players: a forecast skater and his game.
const (
	fixtureSkater int64 = 8001
	fixtureGame   int64 = 900
)

func renderFixtureInput(t *testing.T) Input {
	t.Helper()
	rules := testRules(t)
	home := goalieTotals(1, 28, 30, 2, 3600)
	home[Goals], home[Wins] = 4, 1
	away := goalieTotals(2, 50, 55, 5, 7200)
	away[Goals], away[PenaltyMinutes], away[Wins] = 5, 6, 1
	const skater, game = fixtureSkater, fixtureGame
	return Input{Rules: rules, Draws: 4,
		Teams: [2]Team{{TeamID: teamHome, Current: home, Starts: []Start{skaterStart(skater, game), skaterStart(8009, game)}},
			{TeamID: teamAway, Current: away}},
		Games: map[int64]forecast.PlayerGameDraws{skater: drawsOf(game,
			line(t, map[projection.Stat]int32{projection.StatGoals: 0}), line(t, map[projection.Stat]int32{projection.StatGoals: 1}),
			line(t, map[projection.Stat]int32{projection.StatGoals: 0, projection.StatPenaltyMinutes: 2}),
			line(t, map[projection.Stat]int32{projection.StatGoals: 2}))},
	}
}

func renderFixture(t *testing.T) Report {
	t.Helper()
	in := renderFixtureInput(t)
	rules, home, away := in.Rules, in.Teams[0].Current, in.Teams[1].Current
	const skater = fixtureSkater
	odds, err := Simulate(in)
	require.NoError(t, err)
	report := Report{
		Season: 2026, LeagueID: testLeagueID, LeagueKey: rules.LeagueKey, Rules: rules,
		Now: time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC), Today: testDay,
		Week: 10, WeekSource: WeekImported, WeekStart: testDay.AddDate(0, 0, -2), WeekEnd: testDay,
		CurrentThrough: testDay.AddDate(0, 0, -1),
		Teams: [2]TeamReport{
			{TeamID: teamHome, Name: "Home", Current: home, RosterDate: testDay,
				Lineups: []Lineup{{Date: testDay, Started: []int{int(skater), 8009}}}},
			{TeamID: teamAway, Name: "Away", Current: away, RosterDate: testDay, Lineups: []Lineup{{Date: testDay}}},
		},
		Players: map[int]string{int(skater): "Home Skater"},
		Draws:   4, Seed: 1,
		Forecast: forecast.Coverage{Players: 40, ProjectionPrior: 38, CohortPrior: 2, Sparse: 1, PlayedGames: 400, ScheduledGames: 1},
		Odds:     odds,
	}
	report.Rules.Issues = []planner.RuleIssue{{Rule: planner.RuleMaxAdds, Kind: planner.IssueMissing, Detail: "not stated"}}
	report.Warnings = report.warnings()
	return report
}

func TestRenderMarkdownMatchesTheGoldenReport(t *testing.T) {
	var b strings.Builder
	require.NoError(t, RenderMarkdown(&b, renderFixture(t)))

	path := filepath.Join("testdata", "report.md")
	if *updateGolden {
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String())
}
