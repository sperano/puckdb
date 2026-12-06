package replayfantasy

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/yahoolink"
)

const testUserID = "0b8f8f3e-6a4d-4c1e-9a43-5b6f1d2c3e4f"

// fakeLinks answers one user's links, recording the user and allowlist.
type fakeLinks struct {
	links     []yahoolink.Link
	err       error
	users     []pgtype.UUID
	allowlist [][]int32
}

func (f *fakeLinks) ListUserTeams(_ context.Context, userID pgtype.UUID, leagueIDs []int32) ([]yahoolink.Link, error) {
	f.users = append(f.users, userID)
	f.allowlist = append(f.allowlist, leagueIDs)
	return f.links, f.err
}

// fakeStore answers one game, and records the teams Night was asked for.
type fakeStore struct {
	game    Game
	gameErr error
	asked   []Team
}

func (f *fakeStore) Game(context.Context, int64) (Game, error) { return f.game, f.gameErr }

func (f *fakeStore) Night(_ context.Context, gameID int64, team Team) (Night, error) {
	f.asked = append(f.asked, team)
	return Night{Team: team, GameID: gameID, Roster: RosterAvailable}, nil
}

// thisSeason and lastSeason are a link in the game's season (2024) and the
// same user's team of the season before.
var (
	thisSeason = yahoolink.Link{LeagueID: nightLeag, LeagueName: "Pool", TeamID: nightTeam, TeamName: "Mine", Season: 2024}
	lastSeason = yahoolink.Link{LeagueID: nightLeag - 1, LeagueName: "Old pool", TeamID: nightTeam, TeamName: "Old", Season: 2023}
)

func newTestService(links *fakeLinks, store *fakeStore) *Service {
	return NewService(links, store, []int32{nightLeag, nightLeag - 1})
}

func TestTeamsListsTheUsersTeamsOfTheGamesSeason(t *testing.T) {
	links := &fakeLinks{links: []yahoolink.Link{lastSeason, thisSeason}}
	svc := newTestService(links, &fakeStore{game: testGame})

	teams, err := svc.Teams(context.Background(), testUserID, nightGame)

	require.NoError(t, err)
	assert.Equal(t, []Team{testTeam}, teams)
	require.Len(t, links.users, 1)
	var want pgtype.UUID
	require.NoError(t, want.Scan(testUserID))
	assert.Equal(t, want, links.users[0])
	assert.Equal(t, [][]int32{{nightLeag, nightLeag - 1}}, links.allowlist, "the allowlist reaches the link query")
}

func TestNightServesOnlyTheUsersTeamOfTheGamesSeason(t *testing.T) {
	links := &fakeLinks{links: []yahoolink.Link{lastSeason, thisSeason}}
	store := &fakeStore{game: testGame}
	svc := newTestService(links, store)
	ctx := context.Background()

	night, err := svc.Night(ctx, testUserID, nightGame, nightLeag, nightTeam)
	require.NoError(t, err)
	assert.Equal(t, testTeam, night.Team)

	_, err = svc.Night(ctx, testUserID, nightGame, nightLeag, nightTeam+1)
	require.ErrorIs(t, err, ErrTeamNotLinked, "another team of a linked league")
	_, err = svc.Night(ctx, testUserID, nightGame, lastSeason.LeagueID, lastSeason.TeamID)
	require.ErrorIs(t, err, ErrTeamNotLinked, "the user's own team of another season")
	assert.Equal(t, []Team{testTeam}, store.asked, "a refused team is never read")
}

func TestServiceErrors(t *testing.T) {
	ctx := context.Background()
	links := &fakeLinks{}
	_, err := newTestService(links, &fakeStore{gameErr: ErrGameNotFound}).Night(ctx, testUserID, nightGame, nightLeag, nightTeam)
	require.ErrorIs(t, err, ErrGameNotFound)
	_, err = newTestService(links, &fakeStore{gameErr: ErrGameNotFound}).Teams(ctx, testUserID, nightGame)
	require.ErrorIs(t, err, ErrGameNotFound)
	assert.Empty(t, links.users, "an unknown game lists no links")

	_, err = newTestService(links, &fakeStore{game: testGame}).Teams(ctx, "not-a-uuid", nightGame)
	require.ErrorContains(t, err, "user id")

	boom := errors.New("boom")
	_, err = newTestService(&fakeLinks{err: boom}, &fakeStore{game: testGame}).Night(ctx, testUserID, nightGame, nightLeag, nightTeam)
	require.ErrorIs(t, err, boom)
}
