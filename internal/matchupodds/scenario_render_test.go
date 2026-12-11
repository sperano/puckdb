package matchupodds

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scenarioFixture is the render fixture's week with two scenarios: benching
// the skater (simulated on the same draws) and an impossible pickup.
func scenarioFixture(t *testing.T) ScenarioReport {
	t.Helper()
	base := renderFixture(t)
	in := renderFixtureInput(t)
	_, baseDraws, err := simulate(in, true)
	require.NoError(t, err)
	benched := in
	benched.Teams[0].Starts = benched.Teams[0].Starts[1:]
	odds, draws, err := simulate(benched, true)
	require.NoError(t, err)
	change := compareDraws(in.Rules.Categories, baseDraws, draws)
	bench := Scenario{Name: "sit the skater", Bench: []LineupChange{{YahooPlayerID: int(fixtureSkater), Dates: []time.Time{testDay}}}}
	return ScenarioReport{
		Report:       base,
		PointsStdErr: meanStdErr(len(baseDraws.overall), func(d int) float64 { return points(baseDraws.overall[d]) }),
		Scenarios: []ScenarioResult{
			{Scenario: bench, Notes: []string{"Home Skater stays in the lineup on 2026-12-09: locked in a starting seat by a game already started"}, Lineups: []Lineup{{Date: testDay, Started: []int{8009}}}, Coverage: odds.Coverage[0],
				Odds: odds, Change: change, Verdict: verdictOf(change.Points)},
			{Scenario: Scenario{Pickups: []Pickup{{AddYahooPlayerID: 77, DropYahooPlayerID: int(fixtureSkater), From: testDay}}},
				Problems: []string{"Yahoo player 77 is not an unrostered player of the league's pool on its latest imported roster day"}},
		},
	}
}

func TestRenderScenariosMarkdownMatchesTheGoldenReport(t *testing.T) {
	var b strings.Builder
	require.NoError(t, RenderScenariosMarkdown(&b, scenarioFixture(t)))

	path := filepath.Join("testdata", "scenarios.md")
	if *updateGolden {
		require.NoError(t, os.WriteFile(path, []byte(b.String()), 0o644))
	}
	want, err := os.ReadFile(path)
	require.NoError(t, err)
	assert.Equal(t, string(want), b.String())
}
