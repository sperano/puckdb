package graph

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/replayfantasy"
)

const (
	fantasyUser   = "user-7"
	fantasyLeague = 29249
	fantasyTeam   = 7
	fantasyYahoo  = 6743
	fantasyOther  = 2024020034
)

// fakeReplayFantasy answers one night or err, recording each call.
type fakeReplayFantasy struct {
	teams []replayfantasy.Team
	night replayfantasy.Night
	err   error
	calls []string
}

func (f *fakeReplayFantasy) Teams(_ context.Context, userID string, gameID int64) ([]replayfantasy.Team, error) {
	f.calls = append(f.calls, fmt.Sprintf("teams %s %d", userID, gameID))
	return f.teams, f.err
}

func (f *fakeReplayFantasy) Night(_ context.Context, userID string, gameID int64, leagueID, teamID int32) (replayfantasy.Night, error) {
	f.calls = append(f.calls, fmt.Sprintf("night %s %d %d.%d", userID, gameID, leagueID, teamID))
	return f.night, f.err
}

var fantasyTeamFixture = replayfantasy.Team{LeagueID: fantasyLeague, LeagueName: "Pool", TeamID: fantasyTeam, TeamName: "Mine", Season: 2024}

// newFantasyServer serves the schema with fantasyUser as the request's user,
// or none when anonymous.
func newFantasyServer(t *testing.T, reader ReplayFantasyReader, anonymous bool) *httptest.Server {
	t.Helper()
	schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{ReplayFantasy: reader}}))
	schema.AddTransport(transport.POST{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !anonymous {
			r = r.WithContext(appuser.WithUser(r.Context(), appuser.User{ID: fantasyUser}))
		}
		schema.ServeHTTP(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

const fantasyNightQuery = `query($game: Int64!, $league: Int!, $team: Int!) {
	replayFantasyNight(gameId: $game, leagueId: $league, teamId: $team) {
		team { leagueId leagueName teamId teamName season } gameId date roster
		players { yahooPlayerId nhlPlayerId name selectedPosition status teamId otherGameId }
	}
}`

func TestReplayFantasyNightServesTheCallersTeam(t *testing.T) {
	reader := &fakeReplayFantasy{night: replayfantasy.Night{
		Team: fantasyTeamFixture, GameID: replayGameID, Date: "2024-10-12", Roster: replayfantasy.RosterAvailable,
		Players: []replayfantasy.Player{
			{YahooPlayerID: fantasyYahoo, NHLPlayerID: ptrTo(int64(replaySkater)), Name: "Some Skater", SelectedPosition: "C",
				Status: replayfantasy.StatusOtherGame, TeamID: ptrTo(int64(replayHome)), OtherGameID: ptrTo(int64(fantasyOther))},
			{YahooPlayerID: fantasyYahoo + 1, Name: "", SelectedPosition: "BN", Status: replayfantasy.StatusUnmatched},
		},
	}}
	server := newFantasyServer(t, reader, false)

	resp := postGraphQL(t, server, nil, fantasyNightQuery, map[string]any{"game": replayGameID, "league": fantasyLeague, "team": fantasyTeam})

	require.Empty(t, resp.Errors)
	assert.Equal(t, []string{fmt.Sprintf("night %s %d %d.%d", fantasyUser, replayGameID, fantasyLeague, fantasyTeam)}, reader.calls)
	assert.JSONEq(t, fmt.Sprintf(`{"replayFantasyNight":{
		"team":{"leagueId":%d,"leagueName":"Pool","teamId":%d,"teamName":"Mine","season":2024},
		"gameId":%d,"date":"2024-10-12","roster":"available",
		"players":[
			{"yahooPlayerId":%d,"nhlPlayerId":%d,"name":"Some Skater","selectedPosition":"C","status":"other_game","teamId":%d,"otherGameId":%d},
			{"yahooPlayerId":%d,"nhlPlayerId":null,"name":"","selectedPosition":"BN","status":"unmatched","teamId":null,"otherGameId":null}]}}`,
		fantasyLeague, fantasyTeam, replayGameID, fantasyYahoo, replaySkater, replayHome, fantasyOther, fantasyYahoo+1),
		string(resp.Data))
}

func TestReplayFantasyNightRefusesAnotherTeamWithItsCode(t *testing.T) {
	server := newFantasyServer(t, &fakeReplayFantasy{err: replayfantasy.ErrTeamNotLinked}, false)

	resp := postGraphQL(t, server, nil, fantasyNightQuery, map[string]any{"game": replayGameID, "league": fantasyLeague, "team": fantasyTeam + 1})

	require.Len(t, resp.Errors, 1)
	assert.Equal(t, replayfantasy.ErrTeamNotLinked.Error(), resp.Errors[0].Message)
	assert.Equal(t, ErrorCodeTeamNotLinked, resp.Errors[0].Extensions["code"])
	assert.JSONEq(t, `{"replayFantasyNight":null}`, string(resp.Data))
}

func TestReplayFantasyTeamsServesTheCallersTeams(t *testing.T) {
	reader := &fakeReplayFantasy{teams: []replayfantasy.Team{fantasyTeamFixture}}
	server := newFantasyServer(t, reader, false)

	resp := postGraphQL(t, server, nil, `query($game: Int64!) { replayFantasyTeams(gameId: $game) { leagueId leagueName teamId teamName season } }`,
		map[string]any{"game": replayGameID})

	require.Empty(t, resp.Errors)
	assert.Equal(t, []string{fmt.Sprintf("teams %s %d", fantasyUser, replayGameID)}, reader.calls)
	assert.JSONEq(t, fmt.Sprintf(`{"replayFantasyTeams":[{"leagueId":%d,"leagueName":"Pool","teamId":%d,"teamName":"Mine","season":2024}]}`,
		fantasyLeague, fantasyTeam), string(resp.Data))
}

// An anonymous request is refused before the reader is asked anything.
func TestReplayFantasyRequiresALoginIdentity(t *testing.T) {
	reader := &fakeReplayFantasy{}
	r := &Resolver{ReplayFantasy: reader}
	ctx := context.Background()

	_, err := r.replayFantasyTeams(ctx, replayGameID)
	require.ErrorIs(t, err, appuser.ErrUnauthenticated)
	_, err = r.replayFantasyNight(ctx, replayGameID, fantasyLeague, fantasyTeam)
	require.ErrorIs(t, err, appuser.ErrUnauthenticated)
	assert.Empty(t, reader.calls)

	server := newFantasyServer(t, reader, true)
	resp := postGraphQL(t, server, nil, fantasyNightQuery, map[string]any{"game": replayGameID, "league": fantasyLeague, "team": fantasyTeam})
	require.Len(t, resp.Errors, 1)
	assert.Equal(t, appuser.ErrUnauthenticated.Error(), resp.Errors[0].Message)
	assert.Empty(t, reader.calls)
}

func TestReplayFantasyUnknownGameIsNull(t *testing.T) {
	reader := &fakeReplayFantasy{err: fmt.Errorf("load: %w", replayfantasy.ErrGameNotFound)}
	r := &Resolver{ReplayFantasy: reader}
	ctx := appuser.WithUser(context.Background(), appuser.User{ID: fantasyUser})

	teams, err := r.replayFantasyTeams(ctx, replayGameID)
	require.NoError(t, err)
	assert.Nil(t, teams)
	night, err := r.replayFantasyNight(ctx, replayGameID, fantasyLeague, fantasyTeam)
	require.NoError(t, err)
	assert.Nil(t, night)
}

func TestReplayFantasyErrors(t *testing.T) {
	ctx := appuser.WithUser(context.Background(), appuser.User{ID: fantasyUser})

	_, err := (&Resolver{}).replayFantasyTeams(ctx, replayGameID)
	require.ErrorIs(t, err, errReplayFantasyNotConfigured)
	_, err = (&Resolver{}).replayFantasyNight(ctx, replayGameID, fantasyLeague, fantasyTeam)
	require.ErrorIs(t, err, errReplayFantasyNotConfigured)

	reader := &fakeReplayFantasy{}
	r := &Resolver{ReplayFantasy: reader}
	for _, ids := range [][2]int{{0, fantasyTeam}, {fantasyLeague, -1}, {math.MaxInt32 + 1, fantasyTeam}, {fantasyLeague, math.MaxInt32 + 1}} {
		_, err = r.replayFantasyNight(ctx, replayGameID, ids[0], ids[1])
		require.ErrorIs(t, err, errInvalidFantasyID, "ids %v", ids)
	}
	assert.Empty(t, reader.calls, "an invalid ID never reaches the reader")

	r = &Resolver{ReplayFantasy: &fakeReplayFantasy{err: errors.New("pq: relation does not exist")}}
	_, err = r.replayFantasyNight(ctx, replayGameID, fantasyLeague, fantasyTeam)
	require.ErrorIs(t, err, errMauriceInternal, "driver text never reaches the client")
	_, err = r.replayFantasyTeams(ctx, replayGameID)
	require.ErrorIs(t, err, errMauriceInternal)

	r = &Resolver{ReplayFantasy: &fakeReplayFantasy{err: context.Canceled}}
	_, err = r.replayFantasyNight(ctx, replayGameID, fantasyLeague, fantasyTeam)
	require.ErrorIs(t, err, context.Canceled)
}
