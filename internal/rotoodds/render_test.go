package rotoodds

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
)

var updateGolden = flag.Bool("update", false, "rewrite the golden reports")

// renderFixture is a three-team league one day before its end under a
// limit of 3 games per slot: Alpha leads goals and has two starts left, one
// of a player the forecast lacks; Beta's C games are exhausted.
func renderFixture(t *testing.T) Report {
	t.Helper()
	rules := testRules(t, 3)
	in := Input{Rules: rules, Draws: 4, Teams: []Team{
		{TeamID: teamAlpha, Current: plus(goals(12), goalie(3, 2, 85, 90, 5, 3*3600)), Used: map[string]int64{"C": 4, "G": 3},
			Starts: []Start{start(skaterA, "C", game1, 6), {Date: day(1, 6), YahooPlayerID: 9, NHLPlayerID: 8009, Slot: "Util", GameID: game1}}},
		{TeamID: teamBeta, Current: plus(goals(11), goalie(2, 2, 58, 60, 2, 2*3600)), Used: map[string]int64{"C": 6, "G": 2},
			Starts: []Start{start(skaterB, "C", game1, 6)}},
		{TeamID: teamGamma, Current: goals(4), Used: map[string]int64{"C": 2}},
	}}
	lines := []forecast.Line{skaterLine(t, 0), skaterLine(t, 1), skaterLine(t, 0), skaterLine(t, 2)}
	odds, err := Simulate(in, forecast.GameDraws{Draws: 4, Players: map[int64]forecast.PlayerGameDraws{
		skaterA: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{lines}},
		skaterB: {GameIDs: []int64{game1}, Lines: [][]forecast.Line{lines}},
	}})
	require.NoError(t, err)
	report := Report{
		Season: testSeason, LeagueID: testLeagueID, LeagueKey: "477.l.29249", LeagueName: "Roto League", Rules: rules,
		Now: time.Date(2027, 1, 6, 16, 0, 0, 0, time.UTC), Today: day(1, 6), SeasonStart: day(1, 1), SeasonEnd: day(1, 6),
		CurrentThrough: day(1, 5), MissingDayImports: []time.Time{day(1, 2)}, Draws: 4, Seed: 3, Odds: odds,
		Players:  map[int]string{1: "Alpha Skater"},
		Forecast: forecast.Coverage{Players: 40, ProjectionPrior: 38, CohortPrior: 2, Sparse: 1, PlayedGames: 30, ScheduledGames: 2},
		Teams: []TeamReport{
			{TeamID: teamAlpha, Name: "Alpha", RosterDate: day(1, 6)},
			{TeamID: teamBeta, Name: "Beta", RosterDate: day(1, 4), LostGames: 1,
				Schedule: planner.ScheduleCoverage{MissingClubs: []int64{clubB}}},
			{TeamID: teamGamma, Name: "Gamma", RosterDate: day(1, 6), MissingRosterDays: []time.Time{day(1, 3)}, UnmatchedActive: 2},
		},
	}
	for t2 := range report.Teams {
		report.Teams[t2].Current, report.Teams[t2].Used = in.Teams[t2].Current, in.Teams[t2].Used
	}
	report.Warnings = report.warnings()
	return report
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *updateGolden {
		require.NoError(t, os.WriteFile(path, []byte(got), 0o600))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), got)
}

func TestRenderMarkdownMatchesTheGoldenReport(t *testing.T) {
	var b strings.Builder
	require.NoError(t, RenderMarkdown(&b, renderFixture(t)))
	golden(t, "report.md", b.String())
}

func TestRenderMarkdownOfACompletedSeason(t *testing.T) {
	report := renderFixture(t)
	in := Input{Rules: report.Rules, Draws: 1}
	for _, team := range report.Teams {
		in.Teams = append(in.Teams, Team{TeamID: team.TeamID, Current: team.Current, Used: team.Used})
	}
	odds, err := Simulate(in, forecast.GameDraws{Draws: 1})
	require.NoError(t, err)
	report.Odds, report.Today, report.Now = odds, day(1, 7), time.Date(2027, 1, 7, 16, 0, 0, 0, time.UTC)

	var b strings.Builder
	require.NoError(t, RenderMarkdown(&b, report))

	text := b.String()
	assert.Contains(t, text, "- Simulation: none, the season is over: these are the final standings\n")
	assert.Contains(t, text, "No start is left: no category can move.")
	assert.NotContains(t, text, "- Forecast:")
	assert.NotContains(t, warningCodes(report.warnings()), WarnNoStarts)
}

func TestRenderMarkdownOfASettledOddsWithDaysLeft(t *testing.T) {
	report := renderFixture(t)
	report.Odds.Settled = true // Settled itself is derived in simulate_test.go; this checks its rendering

	var b strings.Builder
	require.NoError(t, RenderMarkdown(&b, report))

	assert.Contains(t, b.String(), "- Simulation: none, no team has a start left (see the warnings): these are the current standings\n")
	assert.Contains(t, warningCodes(report.warnings()), WarnNoStarts)
}

func TestRenderBacktestMarkdownMatchesTheGoldenReport(t *testing.T) {
	final := renderFixture(t)
	final.Warnings = nil
	outcomes := []Outcome{
		{Cutoff: day(1, 3), TeamID: teamAlpha, Forecast: []float64{0.7, 0.3, 0}, Current: Place{}, Actual: Place{}},
		{Cutoff: day(1, 3), TeamID: teamBeta, Forecast: []float64{0.3, 0.6, 0.1}, Current: Place{Better: 1}, Actual: Place{Better: 1}},
		{Cutoff: day(1, 3), TeamID: teamGamma, Forecast: []float64{0, 0.1, 0.9}, Current: Place{Better: 2}, Actual: Place{Better: 2}},
	}
	report := BacktestReport{Final: final, Calibration: Calibrate(outcomes), Runs: []BacktestRun{{
		Now: time.Date(2027, 1, 3, 16, 0, 0, 0, time.UTC), Today: day(1, 3), Outcomes: outcomes, Calibration: Calibrate(outcomes),
		Warnings: []Warning{{Code: WarnRosterStale}, {Code: WarnRosterStale}, {Code: WarnUnfinishedGames}},
	}}}

	var b strings.Builder
	require.NoError(t, RenderBacktestMarkdown(&b, report))
	golden(t, "backtest.md", b.String())
}
