package forecast

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/projection"
)

// date returns day d of October 2025 (UTC).
func date(d int) time.Time { return time.Date(2025, time.October, d, 0, 0, 0, 0, time.UTC) }

const (
	// Decay weights with the default half-life of four games: 0.5^(i/4).
	decay1 = 0.8408964152537145
	decay2 = 0.7071067811865476
	decay3 = 0.5946035575013605
)

func TestClubGamesAvailability(t *testing.T) {
	cfg := DefaultConfig()
	clubs := newClubGames([]Game{
		{ID: 1, Date: date(1), HomeTeamID: 10, AwayTeamID: 20},
		{ID: 3, Date: date(3), HomeTeamID: 30, AwayTeamID: 10},
		{ID: 2, Date: date(2), HomeTeamID: 10, AwayTeamID: 30},
		{ID: 4, Date: date(4), HomeTeamID: 10, AwayTeamID: 20},
	})
	took := map[int64]bool{4: true, 2: true}

	t.Run("newest first with decayed weights", func(t *testing.T) {
		got := clubs.availability(cfg, 10, time.Time{}, took)
		require.InDelta(t, 1+decay2, got.played, 1e-12)
		require.InDelta(t, decay1+decay3, got.missed, 1e-12)
	})
	t.Run("stops before since", func(t *testing.T) {
		got := clubs.availability(cfg, 10, date(2), took)
		require.InDelta(t, 1+decay2, got.played, 1e-12)
		require.InDelta(t, decay1, got.missed, 1e-12)
	})
	t.Run("a game on the since date counts", func(t *testing.T) {
		got := clubs.availability(cfg, 10, date(4), took)
		require.Equal(t, availability{played: 1}, got)
	})
	t.Run("unknown club", func(t *testing.T) {
		require.Equal(t, availability{}, clubs.availability(cfg, 99, time.Time{}, took))
	})
}

func TestNewClubGamesOrdersSameDateByID(t *testing.T) {
	clubs := newClubGames([]Game{
		{ID: 5, Date: date(1), HomeTeamID: 10, AwayTeamID: 20},
		{ID: 9, Date: date(1), HomeTeamID: 10, AwayTeamID: 30},
		{ID: 7, Date: date(1), HomeTeamID: 40, AwayTeamID: 10},
	})
	var ids []int64
	for _, g := range clubs[10] {
		ids = append(ids, g.ID)
	}
	require.Equal(t, []int64{9, 7, 5}, ids)
}

func TestHistories(t *testing.T) {
	input := Input{
		Skaters: []SkaterGame{
			{PlayerID: 1, GameID: 1, TeamID: 10, Date: date(1), Position: "W", Goals: 1},
			{PlayerID: 1, GameID: 3, TeamID: 20, Date: date(3), Position: "C", Goals: 2},
			{PlayerID: 2, GameID: 5, TeamID: 10, Date: date(2), Position: "D"},
			{PlayerID: 2, GameID: 6, TeamID: 10, Date: date(2), Position: "L"},
		},
		Goalies: []GoalieGame{
			{PlayerID: 3, GameID: 1, TeamID: 10, Date: date(1), Started: true, TOISeconds: 3600},
			{PlayerID: 3, GameID: 2, TeamID: 10, Date: date(2), TOISeconds: 0},
		},
	}
	got := histories(input)
	require.Len(t, got, 3)

	moved := got[1]
	require.Equal(t, projection.PlayerKindSkater, moved.kind)
	require.Equal(t, int64(20), moved.team)
	require.Equal(t, "C", moved.position)
	require.Equal(t, date(3), moved.since, "since the first game for the latest club")
	require.Equal(t, 2, moved.games)
	require.Equal(t, 3.0, moved.skater.goals)
	require.Equal(t, map[int64]bool{1: true, 3: true}, moved.took)

	tie := got[2]
	require.Equal(t, int64(10), tie.team)
	require.Equal(t, "L", tie.position, "same date: the higher game id is the latest")
	require.True(t, tie.since.IsZero(), "one club: no since")

	goalie := got[3]
	require.Equal(t, projection.PlayerKindGoalie, goalie.kind)
	require.Equal(t, "G", goalie.position)
	require.Equal(t, map[int64]bool{1: true}, goalie.took, "only starts are taken")
	require.Equal(t, 1.0, goalie.goalie.appearances)
}

func TestHistoriesReturnedToFirstClub(t *testing.T) {
	// A player back with a club he left: since is the first game of his
	// current stint, not his first game with the club this season.
	got := histories(Input{Skaters: []SkaterGame{
		{PlayerID: 1, GameID: 1, TeamID: 10, Date: date(1)},
		{PlayerID: 1, GameID: 2, TeamID: 20, Date: date(2)},
		{PlayerID: 1, GameID: 4, TeamID: 10, Date: date(4)},
		{PlayerID: 1, GameID: 3, TeamID: 10, Date: date(3)},
	}})
	require.Equal(t, int64(10), got[1].team)
	require.Equal(t, date(3), got[1].since)
}

func playersInput() Input {
	pid := func(id int64) *int64 { return &id }
	projected := func(id int64, p projection.PlayerProjection) projection.PlayerProjection {
		p.PlayerID = pid(id)
		return p
	}
	zeroGames := projLine(6, projection.PlayerKindSkater, "C", nil)
	only3 := simpleSkaterLine(3, "W", 41, 1000)
	only3.TeamID = pid(10)
	only4 := simpleSkaterLine(4, "W", 41, 1000)
	noID := simpleSkaterLine(0, "W", 41, 1000)
	noID.PlayerID = nil
	asSkater7 := simpleSkaterLine(7, "G", 30, 3600)

	return Input{
		Prior: projection.Snapshot{Config: projConfig(), Players: []projection.PlayerProjection{
			projected(1, fullSkaterLine()),
			projected(2, fullGoalieLine()),
			only3, only4, noID,
			projected(6, zeroGames),
			projected(7, asSkater7),
		}},
		Played: []Game{
			{ID: 1, Date: date(1), HomeTeamID: 10, AwayTeamID: 20},
			{ID: 2, Date: date(2), HomeTeamID: 10, AwayTeamID: 30},
			{ID: 3, Date: date(3), HomeTeamID: 20, AwayTeamID: 30},
		},
		Schedule: []Game{{ID: 4, Date: date(5)}, {ID: 5, Date: date(6)}},
		Skaters: []SkaterGame{
			{PlayerID: 1, GameID: 2, TeamID: 10, Date: date(2), Position: "C"},
			{PlayerID: 2, GameID: 2, TeamID: 30, Date: date(2), Position: "C"},
			{PlayerID: 6, GameID: 3, TeamID: 30, Date: date(3), Position: "C"},
		},
		Goalies: []GoalieGame{
			{PlayerID: 5, GameID: 3, TeamID: 20, Date: date(3), Started: true, TOISeconds: 3600},
			{PlayerID: 7, GameID: 3, TeamID: 30, Date: date(3), Started: false},
		},
	}
}

func byID(players []player) map[int64]player {
	m := map[int64]player{}
	for _, p := range players {
		m[p.id] = p
	}
	return m
}

func TestBuildPlayersSetAndCoverage(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SparseGames = 1
	players, coverage := buildPlayers(cfg, playersInput())

	var ids []int64
	for _, p := range players {
		ids = append(ids, p.id)
	}
	require.Equal(t, []int64{1, 2, 3, 5, 6, 7}, ids, "sorted by id; no club or nil id skipped")
	require.Equal(t, Coverage{
		Players: 6, ProjectionPrior: 2, CohortPrior: 4, Sparse: 1,
		SkippedNoClub: 2, PlayedGames: 3, ScheduledGames: 2,
	}, coverage)
}

func TestBuildPlayersPriorsAndClubs(t *testing.T) {
	players, _ := buildPlayers(DefaultConfig(), playersInput())
	got := byID(players)

	p1 := got[1]
	require.Equal(t, PriorProjection, p1.source)
	require.Equal(t, int64(10), p1.team)
	require.Equal(t, 1, p1.games)
	require.InDelta(t, 1200, p1.skaterPrior.toi, 1e-9)
	require.InDelta(t, 1, p1.avail.played, 1e-12)
	require.InDelta(t, decay1, p1.avail.missed, 1e-12)
	require.Equal(t, availability{played: 1, missed: 1}, p1.paceAvail, "pace availability is undecayed")

	p2 := got[2]
	require.Equal(t, PriorCohort, p2.source, "projected as a goalie, played as a skater")
	require.Equal(t, projection.PlayerKindSkater, p2.kind)
	// Forwards of at least 20 projected games: 1200, 1000, 1000, 1000.
	require.InDelta(t, 1000, p2.skaterPrior.toi, 1e-9, "forward cohort median")
	require.Equal(t, int64(30), p2.team)

	p3 := got[3]
	require.Equal(t, PriorProjection, p3.source)
	require.Equal(t, int64(10), p3.team, "projected club")
	require.Equal(t, projection.PlayerKindSkater, p3.kind)
	require.Equal(t, "W", p3.position)
	require.Equal(t, 0, p3.games)
	require.InDelta(t, 1000, p3.skaterPrior.toi, 1e-9)
	require.InDelta(t, 0, p3.avail.played, 1e-12)
	require.InDelta(t, 1+decay1, p3.avail.missed, 1e-12)

	p5 := got[5]
	require.Equal(t, projection.PlayerKindGoalie, p5.kind)
	require.Equal(t, PriorCohort, p5.source)
	require.InDelta(t, 50.0/82, p5.goaliePrior.startShare, 1e-12)
	require.InDelta(t, 1, p5.avail.played, 1e-12)
	require.InDelta(t, decay1, p5.avail.missed, 1e-12)

	p6 := got[6]
	require.Equal(t, PriorCohort, p6.source, "projection with no games")

	p7 := got[7]
	require.Equal(t, projection.PlayerKindGoalie, p7.kind)
	require.Equal(t, PriorCohort, p7.source, "projected as a skater, played as a goalie")
	require.Equal(t, 0.0, p7.history.goalie.starts)
}

func TestBuildPlayersReturnedPlayerMissesOnlyHisCurrentStint(t *testing.T) {
	// Club 10 plays on days 1 to 4; the player is with club 20 on day 2,
	// back with club 10 from day 4. Club 10's days 2 and 3 are not his to
	// miss.
	input := Input{
		Prior: projection.Snapshot{Config: projConfig()},
		Played: []Game{
			{ID: 1, Date: date(1), HomeTeamID: 10, AwayTeamID: 30},
			{ID: 2, Date: date(2), HomeTeamID: 10, AwayTeamID: 30},
			{ID: 5, Date: date(2), HomeTeamID: 20, AwayTeamID: 40},
			{ID: 3, Date: date(3), HomeTeamID: 10, AwayTeamID: 30},
			{ID: 4, Date: date(4), HomeTeamID: 10, AwayTeamID: 30},
		},
		Skaters: []SkaterGame{
			{PlayerID: 1, GameID: 1, TeamID: 10, Date: date(1), Position: "C"},
			{PlayerID: 1, GameID: 5, TeamID: 20, Date: date(2), Position: "C"},
			{PlayerID: 1, GameID: 4, TeamID: 10, Date: date(4), Position: "C"},
		},
	}
	players, _ := buildPlayers(DefaultConfig(), input)
	require.Len(t, players, 1)
	require.Equal(t, int64(10), players[0].team)
	require.Equal(t, availability{played: 1}, players[0].avail)
	require.Equal(t, availability{played: 1}, players[0].paceAvail)
}
