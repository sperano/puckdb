package simulation

import (
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/fixtures/simfixtures"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The research fixture replays 2024-11-15 of the fixture season. Every
// player and team except the sim-date debutant (rsLateDebut) has a game
// the day before the sim date or earlier (visible); they also have one on
// the sim date or after it (hidden), plus older and preseason games where
// a tool reads them. Every stat column of a visible current-season row
// (the goalie's decisions included: a win, a regulation loss and an
// overtime loss) has its own non-zero value, so a column read in place of
// another shows; the prior seasons' goalie row has only a win.
const (
	rsAsOf = "2024-11-15"

	rsEDM = 10
	rsCGY = 20
	rsVAN = 30

	rsGameNov10    = 2024020001 // EDM 4-1 CGY
	rsGameNov12    = 2024020005 // CGY 5-2 EDM
	rsGameNov14    = 2024020002 // CGY 3-2 EDM in OT
	rsGameSimDay   = 2024020003 // EDM 9-0 VAN, on the sim date
	rsGameNov16    = 2024020004 // VAN 1-7 EDM, after it
	rsGamePrev     = 2023020001 // previous season
	rsGameOld      = 2021020001 // three seasons back
	rsGamePreseas  = 2024010001 // this season's preseason
	rsMcDavid      = 101
	rsLateDebut    = 102 // first game on the sim date
	rsTraded       = 103 // CGY before the sim date, VAN on it
	rsGoalie       = 201
	rsGoalieTOISec = 3600
	rsGoalieOTSec  = 3900
)

func newResearchFixture(t *testing.T) researcher {
	t.Helper()
	r, _ := newSeededResearchFixture(t)
	return r
}

// newSeededResearchFixture is newResearchFixture with its seeder, for a
// test adding rows of its own.
func newSeededResearchFixture(t *testing.T) (researcher, *simfixtures.Seeder) {
	t.Helper()
	pool := simfixtures.NewPool(t, simfixtures.NewDatabase(t))
	seed := simfixtures.NewSeeder(t, pool)
	seed.Pool("research")
	for _, s := range []struct {
		id           int
		start, endOn string
	}{{20232024, "2023-10-10", "2024-04-18"}, {20222023, "2022-10-07", "2023-04-14"}, {20212022, "2021-10-12", "2022-04-29"}} {
		seed.Exec(`INSERT INTO seasons (id, standings_start, standings_end) VALUES ($1, $2::date, $3::date)`, s.id, s.start, s.endOn)
	}
	for id, abbrev := range map[int]string{rsEDM: "EDM", rsCGY: "CGY", rsVAN: "VAN"} {
		seed.Exec(`INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev, conference_name, conference_abbrev)
			VALUES ($1, $2, $3, $3, 'Pacific', 'P', 'Western', 'W')`, resSeason, id, abbrev)
	}
	player := `INSERT INTO players (id, first_name, last_name, first_name_normalized, last_name_normalized, position)
		VALUES ($1, $2, $3, lower($2), lower($3), $4::player_position)`
	seed.Exec(player, rsMcDavid, "Connor", "McDavid", "C")
	seed.Exec(player, rsLateDebut, "Rookie", "Later", "C")
	seed.Exec(player, rsTraded, "Traded", "Guy", "LW")
	seed.Exec(player, rsGoalie, "Stuart", "Skinner", "G")

	game := `INSERT INTO games (id, season, game_type, game_date, game_state, period_type,
		home_team_id, away_team_id, home_team_score, away_team_score)
		VALUES ($1, $2, $3::game_type, $4::date, 'OFF', $5::period_type, $6, $7, $8, $9)`
	seed.Exec(game, rsGameNov10, resSeason, "regular_season", "2024-11-10", "REG", rsEDM, rsCGY, 4, 1)
	seed.Exec(game, rsGameNov12, resSeason, "regular_season", "2024-11-12", "REG", rsCGY, rsEDM, 5, 2)
	seed.Exec(game, rsGameNov14, resSeason, "regular_season", "2024-11-14", "OT", rsCGY, rsEDM, 3, 2)
	seed.Exec(game, rsGameSimDay, resSeason, "regular_season", rsAsOf, "REG", rsEDM, rsVAN, 9, 0)
	seed.Exec(game, rsGameNov16, resSeason, "regular_season", "2024-11-16", "REG", rsVAN, rsEDM, 1, 7)
	seed.Exec(game, rsGamePrev, 20232024, "regular_season", "2023-12-01", "REG", rsEDM, rsCGY, 2, 1)
	seed.Exec(game, rsGameOld, 20212022, "regular_season", "2021-12-01", "REG", rsEDM, rsCGY, 3, 1)
	seed.Exec(game, rsGamePreseas, resSeason, "preseason", "2024-10-01", "REG", rsEDM, rsCGY, 6, 0)

	skater := `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists,
		plus_minus, penalty_minutes, power_play_points, shots_on_goal, toi_seconds)
		VALUES ($1, $2, $3, $4, 97, 'C', $5, $6, $7, $8, $9, $10, $11)`
	// Columns after is_home: g, a, plus_minus, pim, ppp, sog, toi seconds.
	seed.Exec(skater, rsGameNov10, rsMcDavid, rsEDM, true, 1, 1, 2, 4, 1, 5, 1325)
	seed.Exec(skater, rsGameNov14, rsMcDavid, rsEDM, false, 0, 2, -1, 0, 2, 3, 1259)
	seed.Exec(skater, rsGameSimDay, rsMcDavid, rsEDM, true, 5, 0, 9, 9, 9, 9, 9999)
	seed.Exec(skater, rsGameNov16, rsMcDavid, rsEDM, false, 5, 0, 9, 9, 9, 9, 9999)
	seed.Exec(skater, rsGamePrev, rsMcDavid, rsEDM, true, 2, 0, 1, 2, 1, 6, 1300)
	seed.Exec(skater, rsGameOld, rsMcDavid, rsEDM, true, 3, 0, 3, 6, 2, 8, 1250)
	seed.Exec(skater, rsGamePreseas, rsMcDavid, rsEDM, true, 4, 0, 7, 7, 7, 7, 7777)
	seed.Exec(skater, rsGameSimDay, rsLateDebut, rsVAN, false, 1, 0, 1, 1, 1, 1, 1000)
	seed.Exec(skater, rsGameNov16, rsLateDebut, rsVAN, true, 1, 0, 1, 1, 1, 1, 1000)
	seed.Exec(skater, rsGameNov14, rsTraded, rsCGY, true, 0, 0, 0, 0, 0, 0, 0)
	seed.Exec(skater, rsGameSimDay, rsTraded, rsVAN, false, 0, 0, 0, 0, 0, 0, 0)

	goalie := `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision,
		goals_against, shots_against, saves, toi_seconds)
		VALUES ($1, $2, $3, $4, 74, $5::goalie_decision, $6, $7, $8, $9)`
	seed.Exec(goalie, rsGameNov10, rsGoalie, rsEDM, true, "W", 1, 30, 29, rsGoalieTOISec)
	seed.Exec(goalie, rsGameNov12, rsGoalie, rsEDM, false, "L", 5, 28, 23, rsGoalieTOISec)
	seed.Exec(goalie, rsGameNov14, rsGoalie, rsEDM, false, "OTL", 3, 25, 22, rsGoalieOTSec)
	seed.Exec(goalie, rsGamePrev, rsGoalie, rsEDM, true, "W", 1, 25, 24, rsGoalieTOISec)
	seed.Exec(goalie, rsGameSimDay, rsGoalie, rsEDM, true, "W", 0, 20, 20, rsGoalieTOISec)
	seed.Exec(goalie, rsGameNov16, rsGoalie, rsEDM, false, "L", 7, 30, 23, rsGoalieTOISec)

	standing := `INSERT INTO standings_snapshots (season, date, team_id, team_abbrev, wins, losses, ot_losses, points,
		division_abbrev, division_name) VALUES ($1, $2::date, $3, $4, $5, $6, $7, $8, 'P', 'Pacific')`
	seed.Exec(standing, resSeason, "2024-11-14", rsEDM, "EDM", 5, 4, 1, 11)
	seed.Exec(standing, resSeason, rsAsOf, rsEDM, "EDM", 6, 4, 1, 13)
	seed.Exec(standing, resSeason, "2024-11-16", rsEDM, "EDM", 7, 4, 1, 15)

	return researcher{q: sqlcdb.New(pool), season: resSeason, asOf: pgDate(t, rsAsOf)}, seed
}

func runResearch(t *testing.T, r researcher, act researchAction) string {
	t.Helper()
	got, err := r.run(context.Background(), act)
	require.NoError(t, err)
	return got
}

// search_player finds only players with a game before the sim date, with
// the team of that game: a debut on the sim date is not found, and a
// player traded on it still shows his old club.
func TestSearchPlayerSeesOnlyGamesBeforeTheSimDate(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "players": [
		{"id": 101, "name": "Connor McDavid", "position": "C", "team_id": 10, "team": "EDM", "last_game": "2024-11-14"}]}`,
		runResearch(t, r, SearchPlayerArgs{Name: "McDav"}))
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "players": []}`, runResearch(t, r, SearchPlayerArgs{Name: "later"}))
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "players": [
		{"id": 103, "name": "Traded Guy", "position": "LW", "team_id": 20, "team": "CGY", "last_game": "2024-11-14"}]}`,
		runResearch(t, r, SearchPlayerArgs{Name: "traded"}))
}

// search_player ranks every name match by its latest game: an active
// player is found however many never-played namesakes sort before him.
func TestSearchPlayerFindsAnActivePlayerAmongManyNameMatches(t *testing.T) {
	t.Parallel()
	r, seed := newSeededResearchFixture(t)
	const namesakes = 250 // more than the 200 alphabetical candidates the search once kept
	seed.Exec(`INSERT INTO players (id, first_name, last_name, first_name_normalized, last_name_normalized, position)
		SELECT 5000 + i, 'Traded', 'Aaa' || i, 'traded', 'aaa' || i, 'C' FROM generate_series(1, $1::int) i`, namesakes)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "players": [
		{"id": 103, "name": "Traded Guy", "position": "LW", "team_id": 20, "team": "CGY", "last_game": "2024-11-14"}]}`,
		runResearch(t, r, SearchPlayerArgs{Name: "traded"}))
}

// search_player counts toward its vague-name limit only the name matches
// with a regular-season game before the sim date, as a skater or as a
// goalie: namesakes whose first game is on the sim date or whose only
// earlier game is a preseason one neither count nor show in the refusal,
// and one more played namesake past the limit is refused with the played
// count.
func TestSearchPlayerCountsOnlyPlayedNameMatches(t *testing.T) {
	t.Parallel()
	r, seed := newSeededResearchFixture(t)
	addPlayers := func(from, n int) {
		seed.Exec(`INSERT INTO players (id, first_name, last_name, first_name_normalized, last_name_normalized, position)
			SELECT $1::int + i, 'Traded', 'Bbb' || ($1::int + i), 'traded', 'bbb' || ($1::int + i), 'C' FROM generate_series(1, $2::int) i`, from, n)
	}
	skaters := func(from, n int, gameID int64) {
		addPlayers(from, n)
		seed.Exec(`INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists,
			plus_minus, penalty_minutes, power_play_points, shots_on_goal, toi_seconds)
			SELECT $3::bigint, $1::int + i, $4::bigint, true, 1, 'C', 0, 0, 0, 0, 0, 0, 0 FROM generate_series(1, $2::int) i`,
			from, n, gameID, rsCGY)
	}
	goalies := func(from, n int, gameID int64) {
		addPlayers(from, n)
		seed.Exec(`INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, decision,
			goals_against, shots_against, saves, toi_seconds)
			SELECT $3::bigint, $1::int + i, $4::bigint, true, 1, NULL, 0, 0, 0, 0 FROM generate_series(1, $2::int) i`,
			from, n, gameID, rsCGY)
	}
	// Traded Guy plus these skaters and one goalie: exactly the limit of
	// played matches.
	skaters(10000, searchMaxNameMatches-2, rsGameNov10)
	goalies(20000, 1, rsGameNov10)
	// Not counted: debuts on the sim date, and preseason-only players.
	skaters(30000, 50, rsGameSimDay)
	goalies(40000, 1, rsGameSimDay)
	skaters(50000, 1, rsGamePreseas)
	goalies(60000, 1, rsGamePreseas)
	_, err := r.run(context.Background(), SearchPlayerArgs{Name: "traded"})
	require.NoError(t, err, "the sim-date debutants and preseason-only players are not counted")

	goalies(70000, 1, rsGameNov10)
	_, err = r.run(context.Background(), SearchPlayerArgs{Name: "traded"})
	require.EqualError(t, err, `name "traded" matches 1001 players, more than 1000: give more of the name`)
	assert.True(t, isResearchArgError(err))
}

// player_game_log lists this season's regular-season games before the
// sim date: not the sim date's, the next day's, the preseason's or a
// previous season's.
func TestPlayerGameLogSeesOnlyGamesBeforeTheSimDate(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "player_id": 101, "player": "Connor McDavid", "position": "C", "games": [
		{"date": "2024-11-14", "opponent": "CGY", "home": false, "g": 0, "a": 2, "plus_minus": -1, "pim": 0, "ppp": 2, "sog": 3, "toi": "20:59"},
		{"date": "2024-11-10", "opponent": "CGY", "home": true, "g": 1, "a": 1, "plus_minus": 2, "pim": 4, "ppp": 1, "sog": 5, "toi": "22:05"}]}`,
		runResearch(t, r, PlayerGameLogArgs{PlayerID: rsMcDavid}))
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "player_id": 201, "player": "Stuart Skinner", "position": "G", "games": [
		{"date": "2024-11-14", "opponent": "CGY", "home": false, "decision": "OTL", "shots_against": 25, "saves": 22, "ga": 3, "toi": "65:00"},
		{"date": "2024-11-12", "opponent": "CGY", "home": false, "decision": "L", "shots_against": 28, "saves": 23, "ga": 5, "toi": "60:00"},
		{"date": "2024-11-10", "opponent": "CGY", "home": true, "decision": "W", "shots_against": 30, "saves": 29, "ga": 1, "toi": "60:00"}]}`,
		runResearch(t, r, PlayerGameLogArgs{PlayerID: rsGoalie}))
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "player_id": 102, "player": "Rookie Later", "position": "C", "games": []}`,
		runResearch(t, r, PlayerGameLogArgs{PlayerID: rsLateDebut}))
}

// player_stats_to_date sums the season's games before the sim date, and
// the recent window's (from 2024-11-12 with recent_days 3); nothing of
// the sim date or later.
func TestPlayerStatsToDateSeesOnlyGamesBeforeTheSimDate(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "recent_days": 3, "players": [
		{"id": 101, "name": "Connor McDavid", "position": "C",
		 "season": {"gp": 2, "g": 1, "a": 3, "pts": 4, "plus_minus": 1, "pim": 4, "ppp": 3, "sog": 8, "toi_per_game": "21:32"},
		 "recent": {"gp": 1, "g": 0, "a": 2, "pts": 2, "plus_minus": -1, "pim": 0, "ppp": 2, "sog": 3, "toi_per_game": "20:59"}},
		{"id": 201, "name": "Stuart Skinner", "position": "G",
		 "season": {"gp": 3, "w": 1, "l": 1, "otl": 1, "ga": 9, "gaa": 2.92, "sv_pct": 0.892},
		 "recent": {"gp": 2, "w": 0, "l": 1, "otl": 1, "ga": 8, "gaa": 3.84, "sv_pct": 0.849}},
		{"id": 102, "name": "Rookie Later", "position": "C",
		 "season": {"gp": 0, "g": 0, "a": 0, "pts": 0, "plus_minus": 0, "pim": 0, "ppp": 0, "sog": 0, "toi_per_game": "0:00"},
		 "recent": {"gp": 0, "g": 0, "a": 0, "pts": 0, "plus_minus": 0, "pim": 0, "ppp": 0, "sog": 0, "toi_per_game": "0:00"}}]}`,
		runResearch(t, r, PlayerStatsToDateArgs{PlayerIDs: []int64{rsMcDavid, rsGoalie, rsLateDebut}, RecentDays: ptr64(3)}))
}

// team_schedule scores the games before the sim date; the sim date's and
// later games are listed by date and opponent, never with their score.
func TestTeamScheduleHidesResultsFromTheSimDateOn(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "team_id": 10, "team": "EDM",
		"played": [
			{"date": "2024-11-14", "opponent": "CGY", "home": false, "result": "L", "score": "2-3", "ended": "OT"},
			{"date": "2024-11-12", "opponent": "CGY", "home": false, "result": "L", "score": "2-5", "ended": "REG"},
			{"date": "2024-11-10", "opponent": "CGY", "home": true, "result": "W", "score": "4-1", "ended": "REG"}],
		"scheduled": [
			{"date": "2024-11-15", "opponent": "VAN", "home": true},
			{"date": "2024-11-16", "opponent": "VAN", "home": false}]}`,
		runResearch(t, r, TeamScheduleArgs{TeamID: rsEDM}))
}

// standings_as_of reads the latest snapshot dated before the sim date,
// not the sim date's or a later one.
func TestStandingsAsOfReadsTheLatestSnapshotBeforeTheSimDate(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "standings_after": "2024-11-14", "teams": [
		{"team_id": 10, "team": "EDM", "gp": 10, "w": 5, "l": 4, "otl": 1, "pts": 11, "division": "P"}]}`,
		runResearch(t, r, StandingsAsOfArgs{}))
}

// free_agents ranks by the games before the sim date: the sim date's and
// later goals do not count. A goalie's recent window reads the goalie
// columns of the games inside it.
func TestFreeAgentsSeeOnlyGamesBeforeTheSimDate(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	r.freeAgents = func() []int64 { return []int64{rsMcDavid, rsLateDebut, rsTraded, rsGoalie} }
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "position": "C", "sort_by": "goals", "window": "season",
		"recent_days": 14, "total_matches": 2, "offset": 0, "players": [
		{"id": 101, "name": "Connor McDavid", "position": "C",
		 "season": {"gp": 2, "g": 1, "a": 3, "pts": 4, "plus_minus": 1, "pim": 4, "ppp": 3, "sog": 8, "toi_per_game": "21:32"},
		 "recent": {"gp": 2, "g": 1, "a": 3, "pts": 4, "plus_minus": 1, "pim": 4, "ppp": 3, "sog": 8, "toi_per_game": "21:32"}},
		{"id": 102, "name": "Rookie Later", "position": "C",
		 "season": {"gp": 0, "g": 0, "a": 0, "pts": 0, "plus_minus": 0, "pim": 0, "ppp": 0, "sog": 0, "toi_per_game": "0:00"},
		 "recent": {"gp": 0, "g": 0, "a": 0, "pts": 0, "plus_minus": 0, "pim": 0, "ppp": 0, "sog": 0, "toi_per_game": "0:00"}}]}`,
		runResearch(t, r, FreeAgentsArgs{Position: "C", SortBy: strPtr(sortGoals)}))
	assert.JSONEq(t, `{"as_of": "games before 2024-11-15", "position": "G", "sort_by": "wins", "window": "recent",
		"recent_days": 3, "total_matches": 1, "offset": 0, "players": [
		{"id": 201, "name": "Stuart Skinner", "position": "G",
		 "season": {"gp": 3, "w": 1, "l": 1, "otl": 1, "ga": 9, "gaa": 2.92, "sv_pct": 0.892},
		 "recent": {"gp": 2, "w": 0, "l": 1, "otl": 1, "ga": 8, "gaa": 3.84, "sv_pct": 0.849}}]}`,
		runResearch(t, r, FreeAgentsArgs{Position: "G", Window: strPtr("recent"), RecentDays: ptr64(3)}))
}

// prior_season_stats reads only seasons before the replayed one, within
// the requested number of seasons.
func TestPriorSeasonStatsReadOnlyEarlierSeasons(t *testing.T) {
	t.Parallel()
	r := newResearchFixture(t)
	assert.JSONEq(t, `{"player_id": 101, "player": "Connor McDavid", "position": "C", "seasons": [
		{"season": 20232024, "stats": {"gp": 1, "g": 2, "a": 0, "pts": 2, "plus_minus": 1, "pim": 2, "ppp": 1, "sog": 6, "toi_per_game": "21:40"}}]}`,
		runResearch(t, r, PriorSeasonStatsArgs{PlayerID: rsMcDavid, Seasons: ptr64(2)}))
	assert.JSONEq(t, `{"player_id": 101, "player": "Connor McDavid", "position": "C", "seasons": [
		{"season": 20232024, "stats": {"gp": 1, "g": 2, "a": 0, "pts": 2, "plus_minus": 1, "pim": 2, "ppp": 1, "sog": 6, "toi_per_game": "21:40"}},
		{"season": 20212022, "stats": {"gp": 1, "g": 3, "a": 0, "pts": 3, "plus_minus": 3, "pim": 6, "ppp": 2, "sog": 8, "toi_per_game": "20:50"}}]}`,
		runResearch(t, r, PriorSeasonStatsArgs{PlayerID: rsMcDavid, Seasons: ptr64(3)}))
	assert.JSONEq(t, `{"player_id": 201, "player": "Stuart Skinner", "position": "G", "seasons": [
		{"season": 20232024, "stats": {"gp": 1, "w": 1, "l": 0, "otl": 0, "ga": 1, "gaa": 1, "sv_pct": 0.96}}]}`,
		runResearch(t, r, PriorSeasonStatsArgs{PlayerID: rsGoalie}))
}
