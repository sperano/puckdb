package documentaryview

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/yahoolink"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const viewUser = "018f7d44-5b1d-7e2f-8b5c-f74bc12fb177"

type fakeLinks struct {
	links     []yahoolink.Link
	leagueIDs *[]int32
}

func (f fakeLinks) ListUserTeams(_ context.Context, _ pgtype.UUID, leagueIDs []int32) ([]yahoolink.Link, error) {
	if f.leagueIDs != nil {
		*f.leagueIDs = leagueIDs
	}
	return f.links, nil
}

type fakeLoader struct {
	story Story
	calls []League
}

func (f *fakeLoader) Load(_ context.Context, league League) (Story, error) {
	f.calls = append(f.calls, league)
	return f.story, nil
}

func TestServiceGroupsLinkedTeamsAndAuthorizesLeague(t *testing.T) {
	loader := &fakeLoader{story: Story{From: "2026-10-01"}}
	var leagueIDs []int32
	service := NewService(fakeLinks{leagueIDs: &leagueIDs, links: []yahoolink.Link{
		{LeagueID: 7, LeagueName: "Pool", Season: 2026, TeamID: 1},
		{LeagueID: 7, LeagueName: "Pool", Season: 2026, TeamID: 2},
	}}, loader, []int32{7})

	leagues, err := service.Leagues(t.Context(), viewUser)
	require.NoError(t, err)
	assert.Equal(t, []League{{ID: 7, Name: "Pool", Season: 2026, LinkedTeams: []int32{1, 2}}}, leagues)
	assert.Equal(t, []int32{7}, leagueIDs)
	story, err := service.Story(t.Context(), viewUser, 7)
	require.NoError(t, err)
	assert.Equal(t, "2026-10-01", story.From)
	assert.Equal(t, leagues, loader.calls)
}

func TestServiceRefusesUnlinkedLeagueBeforeLoading(t *testing.T) {
	loader := &fakeLoader{}
	service := NewService(fakeLinks{links: []yahoolink.Link{{LeagueID: 7, TeamID: 1}}}, loader, nil)

	_, err := service.Story(t.Context(), viewUser, 8)
	require.ErrorIs(t, err, ErrLeagueNotLinked)
	assert.Empty(t, loader.calls)
}

func TestServiceRejectsMalformedUserID(t *testing.T) {
	_, err := NewService(fakeLinks{}, &fakeLoader{}, nil).Leagues(t.Context(), "not-a-uuid")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "user id")
}
