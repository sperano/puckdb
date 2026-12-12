package winprob

import (
	"testing"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func storyModel() Model {
	return Model{Version: ModelVersion, Hash: "wp-hash", FeatureNames: featureNames,
		TrainingSeasons: []int32{20222023}, CalibrationSeason: 20232024,
		Coefficients: []float64{0, 2, 0, 0, 0, 0, 0}, Calibration: []CalibrationStep{
			{Upper: 0.4, Value: 0.2}, {Upper: 0.6, Value: 0.5}, {Upper: 1, Value: 0.8},
		}}
}

func storyTimeline() replay.Timeline {
	home, away := int64(10), int64(20)
	return replay.Timeline{Game: replay.Game{ID: 1, Season: 20242025, GameType: "regular_season", Date: "2025-01-01",
		State: "FINAL", LastPeriod: 4, LastPeriodType: replay.PeriodOvertime, HomeTeamID: home, AwayTeamID: away,
		HomeScore: 2, AwayScore: 1}, Duration: 3660,
		Periods: []replay.Period{
			{Number: 1, Type: replay.PeriodRegulation, Start: 0, End: 1200, Length: 1200},
			{Number: 2, Type: replay.PeriodRegulation, Start: 1200, End: 1200, Length: 1200},
			{Number: 3, Type: replay.PeriodRegulation, Start: 2400, End: 1200, Length: 1200},
			{Number: 4, Type: replay.PeriodOvertime, Start: 3600, End: 60, Length: 300},
		},
		Events: []replay.Event{
			{Seq: 0, EventID: 1, Period: 1, PeriodType: replay.PeriodRegulation, Clock: 300, GameSecond: 300, Type: "goal", TeamID: &home, Score: replay.Score{Home: 1}},
			// The corrected log removed an apparent away goal; its normalized score stays 1-0.
			{Seq: 1, EventID: 2, Period: 3, PeriodType: replay.PeriodRegulation, Clock: 600, GameSecond: 3000, Type: "stoppage", TeamID: &away, Score: replay.Score{Home: 1}},
			{Seq: 2, EventID: 3, Period: 4, PeriodType: replay.PeriodOvertime, Clock: 60, GameSecond: 3660, Type: "goal", TeamID: &home, Score: replay.Score{Home: 2, Away: 1}},
		},
		Final: replay.FinalScore{Derived: &replay.Score{Home: 2, Away: 1}, Recorded: replay.Score{Home: 2, Away: 1}, Matches: true}}
}

func TestDatasetUsesFixedClockStatesAndNominalOvertimeTime(t *testing.T) {
	timeline := storyTimeline()
	dataset, err := Dataset(timeline.Game.Season, []replay.Timeline{timeline})
	require.NoError(t, err)
	assert.Equal(t, 61, len(dataset.Rows))
	last := dataset.Rows[len(dataset.Rows)-1]
	assert.True(t, last.Overtime)
	assert.Equal(t, int32(300), last.Remaining, "the first OT snapshot uses nominal OT length, not its known final end")
	assert.True(t, last.HomeWin)
}

func TestDatasetExcludesUnreconciledAndNonfinalGames(t *testing.T) {
	unreconciled := storyTimeline()
	unreconciled.Final.Matches = false
	nonfinal := storyTimeline()
	nonfinal.Game.State = "LIVE"
	_, err := Dataset(unreconciled.Game.Season, []replay.Timeline{unreconciled, nonfinal})
	assert.ErrorIs(t, err, ErrNoTrainingRows)
}

func TestStoryUsesCorrectedScoresAndOnlyReconciledTerminalState(t *testing.T) {
	timeline := storyTimeline()
	story, err := BuildStory(storyModel(), timeline, nil, XGCoverage{})
	require.NoError(t, err)
	assert.Equal(t, replay.Score{Home: 1}, story.Points[2].Score, "the removed goal does not change the model state")
	require.True(t, story.Points[len(story.Points)-1].Terminal)
	assert.Equal(t, 1.0, story.Points[len(story.Points)-1].HomeProbability)

	timeline.Final.Matches = false
	story, err = BuildStory(storyModel(), timeline, nil, XGCoverage{})
	require.NoError(t, err)
	assert.False(t, story.Points[len(story.Points)-1].Terminal)
}

func TestXGIsTurningPointEvidenceNotWinProbability(t *testing.T) {
	timeline := storyTimeline()
	without, err := BuildStory(storyModel(), timeline, nil, XGCoverage{})
	require.NoError(t, err)
	with, err := BuildStory(storyModel(), timeline, map[int64]XGEvidence{1: {ExpectedGoal: 0.91, Goal: true}}, XGCoverage{Available: true})
	require.NoError(t, err)
	assert.Equal(t, without.Points, with.Points)
	require.Len(t, with.TurningPoints, 1)
	turn := with.TurningPoints[0]
	assert.Equal(t, 0, turn.Seq)
	assert.Equal(t, 0.5, turn.BeforeHome)
	assert.Equal(t, 0.8, turn.AfterHome)
	assert.InDelta(t, 0.3, turn.ChangeHome, 1e-12)
	require.NotNil(t, turn.XG)
	assert.Equal(t, 0.91, turn.XG.ExpectedGoal)
}

func TestStoryReturnsEveryTurningPointCandidateForHorizonRanking(t *testing.T) {
	home, away := int64(10), int64(20)
	timeline := replay.Timeline{Game: replay.Game{ID: 1, State: "LIVE", HomeTeamID: home, AwayTeamID: away}}
	for i := range 6 {
		homeScore := int32(i/2 + 1)
		awayScore := int32((i + 1) / 2)
		timeline.Events = append(timeline.Events, replay.Event{
			Seq: i, EventID: int64(i + 1), Period: 1, Clock: int32((i + 1) * 60),
			GameSecond: int32((i + 1) * 60), Type: "goal", Score: replay.Score{Home: homeScore, Away: awayScore},
		})
	}
	story, err := BuildStory(storyModel(), timeline, nil, XGCoverage{})
	require.NoError(t, err)
	require.Len(t, story.TurningPoints, 6)
	assert.Equal(t, []int{0, 1, 2, 3, 4, 5}, []int{
		story.TurningPoints[0].Seq, story.TurningPoints[1].Seq, story.TurningPoints[2].Seq,
		story.TurningPoints[3].Seq, story.TurningPoints[4].Seq, story.TurningPoints[5].Seq,
	})
}

func TestSegmentAtUsesHalfOpenBoundariesAndPeriodEnd(t *testing.T) {
	timeline := replay.Timeline{
		Periods: []replay.Period{{Number: 1, Start: 0, End: 1200}},
		Segments: []replay.Segment{
			{Period: 1, Start: 0, End: 300},
			{Period: 1, Start: 300, End: 1200},
		},
	}
	assert.Same(t, &timeline.Segments[0], segmentAt(timeline, 1, 299))
	assert.Same(t, &timeline.Segments[1], segmentAt(timeline, 1, 300))
	assert.Same(t, &timeline.Segments[1], segmentAt(timeline, 1, 1200))
	assert.Nil(t, segmentAt(timeline, 1, 1201))
}

func TestEventStatePrefersAssignedSegmentStrength(t *testing.T) {
	timeline := replay.Timeline{
		Game:    replay.Game{ID: 1},
		Periods: []replay.Period{{Number: 1, Start: 0, End: 1200, Length: 1200}},
		Segments: []replay.Segment{{Period: 1,
			Home: replay.OnIce{Skaters: []int64{1, 2, 3, 4, 5}},
			Away: replay.OnIce{Skaters: []int64{6, 7, 8, 9}}}},
	}
	event := replay.Event{Period: 1, Segment: 0, Situation: &replay.Situation{HomeSkaters: 4, AwaySkaters: 5}}
	state := eventState(timeline, event)
	assert.True(t, state.StrengthKnown)
	assert.Equal(t, int32(1), state.StrengthDiff)

	event.Segment = -1
	state = eventState(timeline, event)
	assert.True(t, state.StrengthKnown)
	assert.Equal(t, int32(-1), state.StrengthDiff)
}
