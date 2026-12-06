package documentaryview

import (
	"errors"
	"testing"

	"github.com/sperano/puckdb/internal/documentary"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildPreservesSparseCoverage(t *testing.T) {
	story := Build(BuildInput{League: League{ID: 7}, Timeline: documentary.Timeline{
		From: "2026-10-01", To: "2026-10-03",
		Coverage: documentary.Coverage{ExpectedDates: 3, StandingsMissingDates: 3, RosterCapturedDates: 1, RosterMissingDates: 2},
	}})

	assert.Equal(t, TurningPointsAvailable, story.TurningPointsState)
	assert.Equal(t, 3, story.Coverage.ExpectedDates)
	assert.Equal(t, 3, story.Coverage.StandingsMissingDates)
	assert.Equal(t, 1, story.Coverage.RosterCapturedDates)
	assert.Equal(t, 2, story.Coverage.RosterMissingDates)
	assert.Empty(t, story.Events)
}

func TestBuildShowsUnsupportedRulesWithoutDroppingCoverage(t *testing.T) {
	story := Build(BuildInput{Timeline: documentary.Timeline{Coverage: documentary.Coverage{NHLFinalGames: 4}},
		TurningPointErr: errors.New("unsupported scoring type")})

	assert.Equal(t, TurningPointsUnsupported, story.TurningPointsState)
	assert.Equal(t, "unsupported scoring type", story.TurningPointsNote)
	assert.Equal(t, 4, story.Coverage.NHLFinalGames)
	assert.Empty(t, story.Events)
}

func TestBuildCreatesFilterableEventsAndReplaySources(t *testing.T) {
	value := 3.5
	story := Build(BuildInput{Teams: []Team{{ID: 2, Name: "Rivals"}}, PlayerNames: map[int32]string{19: "A Player"},
		TurningPoints: documentary.TurningPoints{MoveProduction: []documentary.ProductionAttribution{{
			MoveKey: "465.l.7.tr.12", MoveType: "add", DecisionDate: "2026-11-02", TeamID: 2, PlayerID: 19,
			Days: 3, Perspective: documentary.PerspectiveHindsight, SourceKeys: []string{"game:2026020123"},
			Categories: []documentary.CategoryTotal{{Label: "G", Value: &value}},
		}}}})

	require.Len(t, story.Events, 1)
	event := story.Events[0]
	assert.Equal(t, KindMove, event.Kind)
	assert.Equal(t, "A Player after add", event.Title)
	assert.Equal(t, int32(2), event.TeamID)
	assert.Equal(t, "2026-11-02", event.Date)
	assert.Equal(t, "Rivals", event.TeamName)
	assert.Equal(t, documentary.PerspectiveHindsight, event.Perspective)
	assert.Equal(t, "Production over 3 roster days", event.Detail)
	assert.Equal(t, []Category{{Label: "G", Value: &value}}, event.Categories)
	assert.Equal(t, []Source{
		{Kind: "move", Key: "465.l.7.tr.12"},
		{Kind: "game", Key: "game:2026020123", URL: "/replay/?game=2026020123"},
	}, event.Sources)
}
