package graph

import (
	"context"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/replay"
)

const (
	replayGameID = 2024020033
	replayHome   = 30
	replayAway   = 55
	replayClipID = 6363
	replayGoalID = 77
	replaySkater = 8478402
)

// fakeReplay answers one game's timeline, or err.
type fakeReplay struct {
	timeline replay.Timeline
	err      error
	asked    []int64
}

func (f *fakeReplay) Timeline(_ context.Context, gameID int64) (replay.Timeline, error) {
	f.asked = append(f.asked, gameID)
	return f.timeline, f.err
}

// replayFixture is a one-goal timeline using every named string type the
// resolvers convert, so each field's mapping is checked.
func replayFixture() replay.Timeline {
	team := int64(replayHome)
	return replay.Timeline{
		Game:     replay.Game{ID: replayGameID, Date: "2024-10-12", State: "OFF", HomeTeamID: replayHome, AwayTeamID: replayAway, HomeScore: 1},
		Periods:  []replay.Period{{Number: 1, Type: replay.PeriodRegulation, End: 1200, Length: 1200, ShiftChart: true}},
		Duration: 1200,
		Events: []replay.Event{{
			Seq: 0, EventID: replayGoalID, Period: 1, PeriodType: replay.PeriodRegulation, Clock: 65, GameSecond: 65,
			Type: "goal", TeamID: &team, Location: &replay.Location{X: 80, Y: -3, Zone: "O"},
			Players: []replay.Player{{PlayerID: replaySkater, Role: "scorer"}},
			Score:   replay.Score{Home: 1}, Highlight: replay.HighlightAvailable,
			HighlightURL: "https://example.test/clip", HighlightClipID: ptrTo(int64(replayClipID)), Segment: 0,
		}},
		Segments: []replay.Segment{{Period: 1, Start: 0, End: 1200,
			Home: replay.OnIce{Skaters: []int64{replaySkater}, Goalies: []int64{}}, Away: replay.OnIce{Skaters: []int64{}, Goalies: []int64{}}}},
		Shootout: []replay.Attempt{},
		Final:    replay.FinalScore{Derived: &replay.Score{Home: 1}, Recorded: replay.Score{Home: 1}, Matches: true},
		Gaps:     []replay.Gap{{Kind: replay.GapClubOffIce, Period: 1, Start: 0, End: 1200, TeamID: ptrTo(int64(replayAway))}},
		Issues:   []replay.Issue{{Kind: replay.IssueEventClockInvalid, Period: 1, EventID: 9, Detail: "garbled"}},
		Coverage: replay.Coverage{Events: 1, LocatableEvents: 1, LocatedEvents: 1, Goals: 1, GoalHighlights: 1, TimedSeconds: 1200},
	}
}

func ptrTo[T any](v T) *T { return &v }

func newReplayServer(t *testing.T, reader ReplayTimelineReader) *httptest.Server {
	t.Helper()
	schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{Replay: reader}}))
	schema.AddTransport(transport.POST{})
	server := httptest.NewServer(schema)
	t.Cleanup(server.Close)
	return server
}

const replayTimelineQuery = `query($id: Int64!) { replayTimeline(gameId: $id) {
	game { id date state homeTeamId awayTeamId homeScore awayScore }
	periods { number type start end length shiftChart }
	duration
	events { eventId periodType clock gameSecond type teamId location { x y zone } players { playerId role }
		score { home away } highlight highlightUrl segment }
	segments { period start end home { skaters goalies } }
	final { derived { home away } matches }
	gaps { kind teamId }
	issues { kind eventId detail }
	coverage { goals goalHighlights }
} }`

func TestReplayTimelineServesTheTimeline(t *testing.T) {
	reader := &fakeReplay{timeline: replayFixture()}
	server := newReplayServer(t, reader)

	resp := postGraphQL(t, server, nil, replayTimelineQuery, map[string]any{"id": replayGameID})
	require.Empty(t, resp.Errors)
	assert.Equal(t, []int64{replayGameID}, reader.asked)
	want := fmt.Sprintf(`{"replayTimeline":{
		"game":{"id":%d,"date":"2024-10-12","state":"OFF","homeTeamId":%d,"awayTeamId":%d,"homeScore":1,"awayScore":0},
		"periods":[{"number":1,"type":"REG","start":0,"end":1200,"length":1200,"shiftChart":true}],
		"duration":1200,
		"events":[{"eventId":%d,"periodType":"REG","clock":65,"gameSecond":65,"type":"goal","teamId":%d,
			"location":{"x":80,"y":-3,"zone":"O"},"players":[{"playerId":%d,"role":"scorer"}],
			"score":{"home":1,"away":0},"highlight":"available","highlightUrl":"https://example.test/clip","segment":0}],
		"segments":[{"period":1,"start":0,"end":1200,"home":{"skaters":[%d],"goalies":[]}}],
		"final":{"derived":{"home":1,"away":0},"matches":true},
		"gaps":[{"kind":"club_off_ice","teamId":%d}],
		"issues":[{"kind":"event_clock_invalid","eventId":9,"detail":"garbled"}],
		"coverage":{"goals":1,"goalHighlights":1}}}`,
		replayGameID, replayHome, replayAway, replayGoalID, replayHome, replaySkater, replaySkater, replayAway)
	assert.JSONEq(t, want, string(resp.Data))
}

func TestReplayTimelineNullForUnknownGame(t *testing.T) {
	server := newReplayServer(t, &fakeReplay{err: fmt.Errorf("load: %w", replay.ErrGameNotFound)})

	resp := postGraphQL(t, server, nil, `query { replayTimeline(gameId: 1) { duration } }`, nil)
	require.Empty(t, resp.Errors)
	assert.JSONEq(t, `{"replayTimeline":null}`, string(resp.Data))
}

func TestReplayTimelineFailsForOversizedGame(t *testing.T) {
	err := fmt.Errorf("%w: 4001 events, at most 4000", replay.ErrTooLarge)
	server := newReplayServer(t, &fakeReplay{err: err})

	resp := postGraphQL(t, server, nil, `query { replayTimeline(gameId: 1) { duration } }`, nil)
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, err.Error(), resp.Errors[0].Message)
	assert.JSONEq(t, `{"replayTimeline":null}`, string(resp.Data))
}

func TestReplayTimelineWithoutStore(t *testing.T) {
	timeline, err := (&Resolver{}).replayTimeline(t.Context(), 1)
	assert.Nil(t, timeline)
	assert.ErrorIs(t, err, errReplayNotConfigured)
}
