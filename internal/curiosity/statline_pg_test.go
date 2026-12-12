package curiosity

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Stat line fixture players.
const (
	defA   = int64(31) // AAA defenseman
	fwdB   = int64(32) // BBB center
	golA   = int64(41) // AAA goalie
	golA2  = int64(42) // AAA backup
	golB   = int64(43) // BBB goalie
	defOld = int64(33) // AAA defenseman of 1995-96
)

// statLineFixture: 2023-24 games 0-2, AAA home v BBB (AAA wins 4-0,
// loses 2-3, wins 5-0), and a 1995-96 game.
//   - defA: game 0 2G 2A 10 hits; game 1 1G 3A 12 hits (a loss); game 2
//     0G 4A 3 hits.
//   - fwdB: game 0 0 points 11 hits.
//   - goalies: golA alone in game 0 (shutout, W), golA + golA2 share
//     game 2 (no shutout), golB plays every game.
//   - defOld: 1995-96, 4 points (hits not recorded then).
func statLineFixture(t *testing.T) *PGStore {
	_, store := statLineFixtureWith(t)
	return store
}

// statLineFixtureWith is statLineFixture, also returning the fixture so a
// test can add rows.
func statLineFixtureWith(t *testing.T) (*fixture, *PGStore) {
	f := newFixture(t)
	f.season(fixSeason)
	f.season(fixOldSeason)
	for id, pos := range map[int64]string{defA: "D", fwdB: "C", golA: "G", golA2: "G", golB: "G", defOld: "D"} {
		f.player(id, "Line", pos, time.Time{}, true)
	}
	scores := [][2]int{{4, 0}, {2, 3}, {5, 0}}
	for n, sc := range scores {
		f.game(fixGame{id: gameID(n), season: fixSeason, date: day(n), home: teamA, away: teamB,
			homeScore: sc[0], awayScore: sc[1]})
	}
	old := int64(1995020001)
	f.game(fixGame{id: old, season: fixOldSeason, date: time.Date(1995, time.November, 1, 0, 0, 0, 0, time.UTC),
		home: teamA, away: teamB, homeScore: 4})
	f.skater(old, defOld, teamA, "D", 1, 3)
	for n, line := range [][3]int{{2, 2, 10}, {1, 3, 12}, {0, 4, 3}} {
		f.skater(gameID(n), defA, teamA, "D", line[0], line[1])
		f.exec(`UPDATE game_skater_stats SET hits = $1 WHERE game_id = $2 AND player_id = $3`, line[2], gameID(n), defA)
	}
	f.skater(gameID(0), fwdB, teamB, "C", 0, 0)
	f.exec(`UPDATE game_skater_stats SET hits = 11 WHERE player_id = $1`, fwdB)
	goalie := func(game, player, team int64, decision *string, ga, toi int) {
		f.exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision,
			goals_against, saves, shots_against, toi_seconds) VALUES ($1, $2, $3, false, 0, $4::goalie_decision, $5, 30, $6, $7)`,
			game, player, team, decision, ga, 30+ga, toi)
	}
	w, l := "W", "L"
	goalie(gameID(0), golA, teamA, &w, 0, 3600)
	goalie(gameID(0), golA2, teamA, nil, 0, 0) // dressed, did not play
	goalie(gameID(1), golA, teamA, &l, 3, 3600)
	goalie(gameID(2), golA, teamA, &w, 0, 1800)
	goalie(gameID(2), golA2, teamA, nil, 0, 1800)
	for n, ga := range []int{4, 2, 5} {
		dec := &l
		if n == 1 {
			dec = &w
		}
		goalie(gameID(n), golB, teamB, dec, ga, 3600)
	}
	return f, NewPGStore(f.pool)
}

func TestStatLinesDefensemanPointsAndHits(t *testing.T) {
	store := statLineFixture(t)
	q := StatLineQuery{
		Scope:    Scope{GameType: RegularSeason, FromSeason: fixOldSeason, ToSeason: fixSeason},
		Position: "D",
		Conditions: []StatCondition{
			{Stat: "points", Op: AtLeast, Value: 4}, {Stat: "hits", Op: AtLeast, Value: 10},
		},
	}

	got, err := store.StatLines(context.Background(), q)
	require.NoError(t, err)

	assert.Equal(t, 19971998, got.SearchedFrom, "hits are recorded from 1997-98")
	assert.Equal(t, fixSeason, got.SearchedTo)
	assert.Contains(t, got.UnsupportedSeasons, fixOldSeason)
	assert.Equal(t, 3, got.EligibleRows, "defA's three games; defOld's season is not searched")
	assert.Equal(t, 2, got.Matches, "games 0 and 1; game 2 has 3 hits")
	assert.InDelta(t, 2.0/3, got.Rarity, 1e-9)
	assert.Equal(t, day(2), got.Cutoff)
	require.Len(t, got.Lines, 2)
	assert.Equal(t, gameID(1), got.Lines[0].GameID, "the latest first")
	l := got.Lines[0]
	assert.Equal(t, []any{defA, "Fix Line", "D", "AAA", teamB, "BBB", ResultLoss, 2, 3},
		[]any{l.PlayerID, l.Name, l.Position, l.Team, l.OpponentID, l.Opponent, l.Result, l.TeamScore, l.OppScore})
	assert.Equal(t, 4, l.Stats["points"])
	assert.Equal(t, 12, l.Stats["hits"])

	q.BeforeGameID = gameID(1)
	since, err := store.StatLines(context.Background(), q)
	require.NoError(t, err)
	require.Len(t, since.Lines, 1)
	assert.Equal(t, gameID(0), since.Lines[0].GameID, "the latest match before game 1")
	assert.Equal(t, day(2), since.Cutoff, "the cutoff is the searched seasons' latest final game, not the filtered rows'")

	q.Outcome = ResultWin
	q.BeforeGameID = 0
	wins, err := store.StatLines(context.Background(), q)
	require.NoError(t, err)
	assert.Equal(t, 1, wins.Matches)
	assert.Equal(t, 2, wins.EligibleRows, "the outcome filters the denominator too")
}

func TestStatLinesPositionFSelectsEveryForward(t *testing.T) {
	f, store := statLineFixtureWith(t)
	// Forwards stored as LW, RW and F, beside fwdB (C): LW 15 hits in game
	// 1, RW 4 hits in game 2 (eligible, no match), F 10 hits in game 2.
	const fwdLW, fwdRW, fwdF = int64(34), int64(35), int64(36)
	for _, fwd := range []struct {
		id   int64
		pos  string
		game int
		hits int
	}{{fwdLW, "LW", 1, 15}, {fwdRW, "RW", 2, 4}, {fwdF, "F", 2, 10}} {
		f.player(fwd.id, "Forward", fwd.pos, time.Time{}, true)
		f.skater(gameID(fwd.game), fwd.id, teamB, fwd.pos, 0, 0)
		f.exec(`UPDATE game_skater_stats SET hits = $1 WHERE player_id = $2`, fwd.hits, fwd.id)
	}

	got, err := store.StatLines(context.Background(), StatLineQuery{
		Scope: scope2324(), Position: "F", Conditions: []StatCondition{{Stat: "hits", Op: AtLeast, Value: 10}},
	})
	require.NoError(t, err)

	assert.Equal(t, 4, got.EligibleRows, "the C, LW, RW and F rows; defA's games are left out")
	assert.Equal(t, 3, got.Matches, "the RW's 4 hits fall short")
	require.Len(t, got.Lines, 3)
	type line struct {
		player   int64
		position string
	}
	lines := make([]line, 0, len(got.Lines))
	for _, l := range got.Lines {
		lines = append(lines, line{l.PlayerID, l.Position})
	}
	assert.Equal(t, []line{{fwdF, "F"}, {fwdLW, "LW"}, {fwdB, "C"}}, lines, "the latest game first")
}

func TestStatLinesPointsSinceTheEarliestSeason(t *testing.T) {
	store := statLineFixture(t)

	got, err := store.StatLines(context.Background(), StatLineQuery{
		Scope:      Scope{GameType: RegularSeason, FromSeason: fixOldSeason, ToSeason: fixSeason},
		Conditions: []StatCondition{{Stat: "points", Op: AtLeast, Value: 4}}, Limit: 1,
	})
	require.NoError(t, err)

	assert.Empty(t, got.UnsupportedSeasons)
	assert.Equal(t, 5, got.EligibleRows, "defA 3, fwdB 1, defOld 1")
	assert.Equal(t, 4, got.Matches)
	assert.Equal(t, Page{Total: 4}, got.Page)
	require.Len(t, got.Lines, 1)
}

func TestStatLinesGoalieShutouts(t *testing.T) {
	store := statLineFixture(t)
	q := StatLineQuery{Scope: scope2324(), Conditions: []StatCondition{{Stat: "shutout", Op: AtLeast, Value: 1}}}

	got, err := store.StatLines(context.Background(), q)
	require.NoError(t, err)

	assert.Equal(t, 7, got.EligibleRows, "golA 3, golA2 1 (his dressed game 0 is no appearance), golB 3")
	require.Len(t, got.Lines, 1, "game 2's shutout is shared and credits nobody")
	assert.Equal(t, golA, got.Lines[0].PlayerID)
	assert.Equal(t, gameID(0), got.Lines[0].GameID)
	assert.Equal(t, "W", got.Lines[0].Decision)
	assert.Equal(t, "G", got.Lines[0].Position)
	assert.Equal(t, 1, got.Lines[0].Stats["shutout"])

	losses, err := store.StatLines(context.Background(), StatLineQuery{Scope: scope2324(), Decision: "L",
		Conditions: []StatCondition{{Stat: "goals_against", Op: AtLeast, Value: 4}}})
	require.NoError(t, err)
	assert.Equal(t, 2, losses.Matches, "golB lost 0-4 and 0-5")
}

func TestStatLinesWithNoSearchableSeason(t *testing.T) {
	got, err := NewPGStore(nil).StatLines(context.Background(), StatLineQuery{
		Scope:      Scope{GameType: RegularSeason, FromSeason: fixOldSeason, ToSeason: fixOldSeason},
		Conditions: []StatCondition{{Stat: "hits", Op: AtLeast, Value: 1}},
	})
	require.NoError(t, err)
	assert.Equal(t, []int{fixOldSeason}, got.UnsupportedSeasons)
	assert.Zero(t, got.SearchedFrom)
}

func TestStatLinesRefuseAnUnknownBeforeGame(t *testing.T) {
	store := statLineFixture(t)
	_, err := store.StatLines(context.Background(), StatLineQuery{Scope: scope2324(), BeforeGameID: 42,
		Conditions: []StatCondition{{Stat: "goals", Op: AtLeast, Value: 1}}})
	assert.ErrorIs(t, err, ErrInvalidQuery)
}
