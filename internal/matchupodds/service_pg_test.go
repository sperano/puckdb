package matchupodds

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// The seeded week runs Monday 2026-11-30 to Sunday 2026-12-06; the clock
// is Friday 2026-12-04 08:00 PT, so Dec 1-3 are played and Dec 4-6 left.
const (
	pgSeason     = 2026
	pgNHLSeason  = 20262027
	pgWeek       = 10
	pgDraws      = 200
	pgClubHome   = 10
	pgClubAway   = 20
	pgClubOther  = 30
	pgClubFourth = 40
	pgUnfinished = 4
	pgLaterGame  = 12
)

var pgNow = time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

func pgDay(month time.Month, d int) time.Time { return time.Date(2026, month, d, 0, 0, 0, 0, time.UTC) }

func pgExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func openOddsDB(t *testing.T) (*pgxpool.Pool, *sqlcdb.Queries) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "games", "players", "season_teams", "nhl_day_imports")
	return pool, sqlcdb.New(pool)
}

func seedOddsRules(t *testing.T, q *sqlcdb.Queries, scoringType string) {
	t.Helper()
	snapshot := testSnapshot(scoringType)
	data, err := json.Marshal(snapshot.Rules)
	require.NoError(t, err)
	_, err = q.UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
		Season: pgSeason, LeagueID: testLeagueID, LeagueKey: snapshot.Rules.LeagueKey, GameKey: pgtype.Int4{Int32: 465, Valid: true},
		Source: string(draft.SourceYahooAPI), SourceSeason: pgSeason, SourceLeagueKey: snapshot.Rules.LeagueKey,
		FetchedAt: pgtype.Timestamptz{Time: pgDay(11, 1), Valid: true}, RulesHash: "seeded-hash", Rules: data,
	})
	require.NoError(t, err)
}

// seedOddsMatchup stores the week's matchup first without dates, as an
// import before the migration did, then with them: the upsert fills them.
func seedOddsMatchup(t *testing.T, q *sqlcdb.Queries) {
	t.Helper()
	for _, dated := range []bool{false, true} {
		params := sqlcdb.UpsertYahooMatchupBatchParams{LeagueID: testLeagueID, Week: pgWeek, Team1ID: teamAway, Team2ID: teamHome}
		if dated {
			params.WeekStart, params.WeekEnd = pgDate(pgDay(11, 30)), pgDate(pgDay(12, 6))
		}
		results := q.UpsertYahooMatchupBatch(context.Background(), []sqlcdb.UpsertYahooMatchupBatchParams{params})
		results.Exec(func(_ int, err error) { require.NoError(t, err) })
	}
}

// seedOddsLeague seeds two teams: Home (3) starts skater 101 (NHL 8001,
// club 10), goalie 102 (8002, club 10) and, on Dec 1, the unmatched 106;
// Away (7) starts skater 103 (8003, club 20) and goalie 104 (8004, club 20),
// with no roster imported on Dec 3.
func seedOddsLeague(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	pgExec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season, scoring_type) VALUES ($1, '465.l.5621', 'Odds League', 2026, 'head')`, testLeagueID)
	pgExec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES ($1, 3, '465.l.5621.t.3', 'Home'), ($1, 7, '465.l.5621.t.7', 'Away')`, testLeagueID)
	pgExec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES
		(8001, 'Home', 'Skater', 101, 10), (8002, 'Home', 'Goalie', 102, 10),
		(8003, 'Away', 'Skater', 103, 20), (8004, 'Away', 'Goalie', 104, 20)`)
	roster := `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position, eligible_positions) VALUES ($1, $2, $3, $4, $5, $6)`
	for _, date := range []time.Time{pgDay(11, 30), pgDay(12, 1), pgDay(12, 2), pgDay(12, 3), pgDay(12, 4)} {
		pgExec(t, pool, roster, testLeagueID, teamHome, date, 101, "C", []string{"C"})
		pgExec(t, pool, roster, testLeagueID, teamHome, date, 102, "G", []string{"G"})
		if date.Equal(pgDay(12, 1)) {
			pgExec(t, pool, roster, testLeagueID, teamHome, date, 106, "C", []string{"C"})
		}
		if !date.Equal(pgDay(12, 3)) {
			pgExec(t, pool, roster, testLeagueID, teamAway, date, 103, "C", []string{"C"})
			pgExec(t, pool, roster, testLeagueID, teamAway, date, 104, "G", []string{"G"})
		}
	}
}

// seedOddsGames: game 1 (Dec 1, club 10) and 2 (Dec 2, club 20) are final;
// game 4 (Dec 3, two clubs nobody rosters) is unfinished; games 11 (Dec 5,
// 10 at 20) and 12 (Dec 6, 20 at 30) are left. Only Dec 1 has a recorded
// NHL day import: Dec 2 and 3 hold imported games (partly recorded days),
// Nov 30 none, so only Nov 30 is reported missing.
func seedOddsGames(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	pgExec(t, pool, `INSERT INTO games (id, season, game_type, game_date, start_time_utc, game_state, game_schedule_state, home_team_id, away_team_id) VALUES
		(1, 20262027, 'regular_season', '2026-12-01', '2026-12-02T00:00:00Z', 'OFF', 'OK', 10, 30),
		(2, 20262027, 'regular_season', '2026-12-02', '2026-12-03T00:00:00Z', 'FINAL', 'OK', 40, 20),
		(4, 20262027, 'regular_season', '2026-12-03', '2026-12-04T00:00:00Z', 'LIVE', 'OK', 30, 40),
		(11, 20262027, 'regular_season', '2026-12-05', '2026-12-06T00:00:00Z', 'FUT', 'OK', 20, 10),
		(12, 20262027, 'regular_season', '2026-12-06', '2026-12-07T00:00:00Z', 'FUT', 'OK', 30, 20)`)
	pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, points, shots_on_goal, toi_seconds) VALUES
		(1, 8001, 10, true, 91, 'C', 2, 1, 3, 5, 1200),
		(2, 8003, 20, false, 19, 'C', 1, 0, 1, 3, 1100)`)
	pgExec(t, pool, `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, decision, shots_against, saves, goals_against, toi_seconds) VALUES
		(1, 8002, 10, true, 31, true, 'W', 30, 28, 2, 3600),
		(2, 8004, 20, false, 35, true, 'W', 25, 24, 1, 3600)`)
	pgExec(t, pool, `INSERT INTO nhl_day_imports (season, date, importer_version, inputs_hash, input_files) VALUES
		(20262027, '2026-12-01', 1, 'h', 1)`)
}

// priorSource reads the season from the database and returns a fixed
// preseason projection instead of generating one.
type priorSource struct {
	*forecast.PGStore
	prior projection.Snapshot
}

func (p priorSource) LoadPrior(context.Context, projection.Config, int) (projection.Snapshot, error) {
	return p.prior, nil
}

func testPrior() projection.Snapshot {
	snapshot := projection.Snapshot{TargetSeason: pgNHLSeason, AsOf: pgDay(10, 1), Config: projection.DefaultConfig()}
	estimates := func(values map[projection.Stat]float64) map[projection.Stat]projection.Estimate {
		out := map[projection.Stat]projection.Estimate{}
		for stat, mean := range values {
			out[stat] = projection.Estimate{Mean: mean, Low: mean * 0.8, High: mean * 1.2}
		}
		return out
	}
	skater := func(id, team int64) projection.PlayerProjection {
		return projection.PlayerProjection{PlayerKey: "s", PlayerID: &id, TeamID: &team, Kind: projection.PlayerKindSkater, Position: "C",
			Values: estimates(map[projection.Stat]float64{
				projection.StatGamesPlayed: 80, projection.StatTOISeconds: 80 * 1100, projection.StatGoals: 30,
				projection.StatAssists: 40, projection.StatShotsOnGoal: 250, projection.StatPenaltyMinutes: 30,
			})}
	}
	goalie := func(id, team int64) projection.PlayerProjection {
		return projection.PlayerProjection{PlayerKey: "g", PlayerID: &id, TeamID: &team, Kind: projection.PlayerKindGoalie, Position: "G",
			Values: estimates(map[projection.Stat]float64{
				projection.StatGamesPlayed: 60, projection.StatGamesStarted: 60, projection.StatTOISeconds: 60 * 3600,
				projection.StatShotsAgainst: 60 * 28, projection.StatSaves: 60 * 28 * 0.91, projection.StatWins: 30, projection.StatShutouts: 3,
			})}
	}
	snapshot.Players = []projection.PlayerProjection{skater(8001, pgClubHome), goalie(8002, pgClubHome), skater(8003, pgClubAway), goalie(8004, pgClubAway)}
	return snapshot
}

func oddsService(pool *pgxpool.Pool, q *sqlcdb.Queries) Service {
	return Service{Queries: q, Forecasts: priorSource{PGStore: forecast.NewPGStore(pool), prior: testPrior()}, Projection: projection.DefaultConfig()}
}

func seedOdds(t *testing.T, scoringType string) Service {
	pool, q := openOddsDB(t)
	seedOddsRules(t, q, scoringType)
	seedOddsLeague(t, pool)
	seedOddsMatchup(t, q)
	seedOddsGames(t, pool)
	return oddsService(pool, q)
}

func oddsRequest() Request {
	return Request{Season: pgSeason, LeagueID: testLeagueID, TeamID: teamHome, Now: pgNow, Draws: pgDraws, Seed: 7}
}

func TestOddsSimulatesTheImportedMatchupWeek(t *testing.T) {
	s := seedOdds(t, "head")

	report, err := s.Odds(context.Background(), oddsRequest())

	require.NoError(t, err)
	assert.Equal(t, pgWeek, report.Week)
	assert.Equal(t, WeekImported, report.WeekSource)
	assert.Equal(t, [2]time.Time{pgDay(11, 30), pgDay(12, 6)}, [2]time.Time{report.WeekStart, report.WeekEnd})
	assert.Equal(t, pgDay(12, 4), report.Today)
	assert.Equal(t, pgDay(12, 3), report.CurrentThrough)
	assert.Equal(t, [2]int{teamHome, teamAway}, [2]int{report.Teams[0].TeamID, report.Teams[1].TeamID})
	assert.Equal(t, [2]string{"Home", "Away"}, [2]string{report.Teams[0].Name, report.Teams[1].Name})

	home := goalieTotals(1, 28, 30, 2, 3600)
	home[Goals], home[Assists], home[Points], home[ShotsOnGoal], home[Wins] = 2, 1, 3, 5, 1
	away := goalieTotals(1, 24, 25, 1, 3600)
	away[Goals], away[Points], away[ShotsOnGoal], away[Wins] = 1, 1, 3, 1
	assert.Equal(t, home, report.Teams[0].Current)
	assert.Equal(t, away, report.Teams[1].Current)
	assert.Equal(t, 1, report.Teams[0].UnmatchedActive)
	assert.Empty(t, report.Teams[0].MissingRosterDays)
	assert.Equal(t, []time.Time{pgDay(12, 3)}, report.Teams[1].MissingRosterDays)
	assert.Equal(t, []time.Time{pgDay(11, 30)}, report.MissingDayImports)
	assert.Equal(t, []int64{pgUnfinished}, report.UnfinishedGames)

	assert.Equal(t, pgDay(12, 4), report.Teams[0].RosterDate)
	require.Len(t, report.Teams[0].Lineups, 3)
	assert.Empty(t, report.Teams[0].Lineups[0].Started, "no game on Dec 4")
	assert.ElementsMatch(t, []int{101, 102}, report.Teams[0].Lineups[1].Started)
	assert.Empty(t, report.Teams[0].Lineups[2].Started)
	assert.ElementsMatch(t, []int{103, 104}, report.Teams[1].Lineups[1].Started)
	assert.ElementsMatch(t, []int{103, 104}, report.Teams[1].Lineups[2].Started)
	assert.Equal(t, TeamCoverage{Starts: 2}, report.Odds.Coverage[0])
	assert.Equal(t, TeamCoverage{Starts: 4}, report.Odds.Coverage[1])
	assert.Equal(t, "Home Skater", report.Name(101))

	odds := report.Odds
	assert.Equal(t, pgDraws, odds.Draws)
	assert.InDelta(t, 1.0, odds.Win+odds.Tie+odds.Loss, probabilityDelta)
	// Each club has one goalie, who starts all its games: Home adds one
	// appearance, Away two, and both reach the minimum of 2 in every draw.
	assert.Equal(t, GoalieGames{Current: 1, Final: Distribution{Mean: 2, P10: 2, P50: 2, P90: 2}}, odds.Goalies[0])
	assert.Equal(t, GoalieGames{Current: 1, Final: Distribution{Mean: 3, P10: 3, P50: 3, P90: 3}}, odds.Goalies[1])
	for _, c := range odds.Categories {
		assert.InDelta(t, 1.0, c.Win+c.Tie+c.Loss, probabilityDelta, c.Category.Abbr)
		if c.Category.Ratio == RatioNone {
			assert.GreaterOrEqual(t, c.Sides[0].Final.Mean, c.Sides[0].Current, "%s counts only grow", c.Category.Abbr)
		}
	}
	wins := oddsOf(t, odds, statWins)
	assert.Positive(t, wins.Loss, "Away has two starts left to Home's one")

	var codes []string
	for _, w := range report.Warnings {
		codes = append(codes, w.Code)
	}
	assert.ElementsMatch(t, []string{WarnMissingDayImports, WarnUnfinishedGames, WarnMissingRosterDays, WarnUnmatchedActive,
		WarnScheduleMissing, WarnScheduleMissing, WarnForecastSparse}, codes, "every seeded player has one game this season: sparse")
	assert.ElementsMatch(t, []int{101, 102, 103, 104}, report.SparseStarters)

	again, err := s.Odds(context.Background(), oddsRequest())
	require.NoError(t, err)
	assert.Equal(t, report.Odds, again.Odds, "the same request and seed give the same odds")
}

func TestOddsOfAWeekThatIsOverUsesTheFinalTotals(t *testing.T) {
	s := seedOdds(t, "head")
	req := oddsRequest()
	req.Week = &Week{OpponentTeamID: teamAway, Start: pgDay(12, 1), End: pgDay(12, 2)}

	report, err := s.Odds(context.Background(), req)

	require.NoError(t, err)
	assert.Equal(t, WeekRequested, report.WeekSource)
	assert.False(t, report.Remaining())
	assert.Equal(t, pgDay(12, 2), report.CurrentThrough)
	assert.Empty(t, report.Teams[0].Lineups)
	assert.Equal(t, forecast.Coverage{}, report.Forecast)
	odds := report.Odds
	assert.Equal(t, 1.0, oddsOf(t, odds, statGoals).Win, "2 goals to 1")
	assert.Equal(t, 1.0, oddsOf(t, odds, statWins).Tie, "below the minimum of 2 on both sides: a tie")
	assert.Equal(t, 1.0, oddsOf(t, odds, statSavePct).Tie, "both below the minimum")
	assert.Equal(t, 1.0, oddsOf(t, odds, statPIM).Tie)
	assert.Equal(t, 1.0, odds.Win, "one category won, none lost")
	assert.Equal(t, 1.0, odds.Goalies[0].BelowMinimum)
}

func TestOddsRefusesLeaguesAndDaysWithoutAMatchup(t *testing.T) {
	t.Run("roto league", func(t *testing.T) {
		s := seedOdds(t, "roto")
		_, err := s.Odds(context.Background(), oddsRequest())
		require.ErrorIs(t, err, ErrUnsupportedFormat)
	})
	t.Run("no matchup covers the day", func(t *testing.T) {
		s := seedOdds(t, "head")
		req := oddsRequest()
		req.Now = time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)
		_, err := s.Odds(context.Background(), req)
		require.ErrorIs(t, err, ErrNoMatchup)
	})
}
