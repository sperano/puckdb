package rotoodds

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// The seeded season runs 2026-12-01 to 2026-12-06. The clock is Friday
// 2026-12-04 08:00 PT: Dec 1-3 are played, games are left on Dec 5 and 6.
const (
	pgNHLSeason = 20262027
	// lostGamesDelta allows a few of the pgDraws draws where a started
	// player does not dress (5% of them).
	lostGamesDelta = 0.05
	pgDraws        = 200
	pgSeed         = 7
	teamAlpha      = 1
	teamBeta       = 2
	teamGamma      = 3
	clubA          = 10
	clubB          = 20
	clubC          = 30
	clubD          = 40
)

var pgNow = time.Date(2026, 12, 4, 16, 0, 0, 0, time.UTC)

func pgDay(d int) time.Time { return time.Date(2026, 12, d, 0, 0, 0, 0, time.UTC) }

func pgExec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func seedRules(t *testing.T, q *sqlcdb.Queries, scoringType string) {
	t.Helper()
	snapshot := testSnapshot(scoringType)
	data, err := json.Marshal(snapshot.Rules)
	require.NoError(t, err)
	_, err = q.UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
		Season: testSeason, LeagueID: testLeagueID, LeagueKey: snapshot.Rules.LeagueKey, GameKey: pgtype.Int4{Int32: 477, Valid: true},
		Source: string(draft.SourceYahooAPI), SourceSeason: testSeason, SourceLeagueKey: snapshot.Rules.LeagueKey,
		FetchedAt: pgtype.Timestamptz{Time: pgDay(1), Valid: true}, RulesHash: "seeded-hash", Rules: data,
	})
	require.NoError(t, err)
}

// seedLeague seeds three teams. Alpha starts skater 101 (NHL 8001, club
// 10) at C and goalie 102 (8002, club 10); Beta skater 103 (8003, club 20)
// and goalie 104 (8004, club 20); Gamma skater 105 (8005, who played for
// club 30 but is on club 20 today) and, on Dec 2, the unmatched 106; Gamma
// has no roster imported on Dec 3.
func seedLeague(t *testing.T, pool *pgxpool.Pool, dated bool) {
	t.Helper()
	start, end := any(nil), any(nil)
	if dated {
		start, end = pgDay(1), pgDay(6)
	}
	pgExec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season, scoring_type, start_date, end_date)
		VALUES ($1, '477.l.29249', 'Roto League', 2026, 'roto', $2, $3)`, testLeagueID, start, end)
	pgExec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name) VALUES
		($1, 1, '477.l.29249.t.1', 'Alpha'), ($1, 2, '477.l.29249.t.2', 'Beta'), ($1, 3, '477.l.29249.t.3', 'Gamma')`, testLeagueID)
	pgExec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES
		(8001, 'Alpha', 'Skater', 101, 10), (8002, 'Alpha', 'Goalie', 102, 10),
		(8003, 'Beta', 'Skater', 103, 20), (8004, 'Beta', 'Goalie', 104, 20), (8005, 'Gamma', 'Skater', 105, 20)`)
	roster := `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position, eligible_positions) VALUES ($1, $2, $3, $4, $5, $6)`
	for d := 1; d <= 4; d++ {
		pgExec(t, pool, roster, testLeagueID, teamAlpha, pgDay(d), 101, "C", []string{"C"})
		pgExec(t, pool, roster, testLeagueID, teamAlpha, pgDay(d), 102, "G", []string{"G"})
		pgExec(t, pool, roster, testLeagueID, teamBeta, pgDay(d), 103, "C", []string{"C"})
		pgExec(t, pool, roster, testLeagueID, teamBeta, pgDay(d), 104, "G", []string{"G"})
		if d != 3 {
			pgExec(t, pool, roster, testLeagueID, teamGamma, pgDay(d), 105, "C", []string{"C"})
		}
		if d == 2 {
			pgExec(t, pool, roster, testLeagueID, teamGamma, pgDay(d), 106, "Util", []string{"C"})
		}
	}
}

// seedGames: games 1 (Dec 1, 10-30), 2 (Dec 2, 40-20) and 3 (Dec 3, 10-20)
// are final; 11 (Dec 5, 20-10) and 12 (Dec 6, 30-40) are left. Every day
// so far has a recorded NHL day import but Dec 2, which holds a game.
func seedGames(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	pgExec(t, pool, `INSERT INTO games (id, season, game_type, game_date, start_time_utc, game_state, game_schedule_state, home_team_id, away_team_id) VALUES
		(1, 20262027, 'regular_season', '2026-12-01', '2026-12-02T00:00:00Z', 'OFF', 'OK', 10, 30),
		(2, 20262027, 'regular_season', '2026-12-02', '2026-12-03T00:00:00Z', 'FINAL', 'OK', 40, 20),
		(3, 20262027, 'regular_season', '2026-12-03', '2026-12-04T00:00:00Z', 'OFF', 'OK', 10, 20),
		(11, 20262027, 'regular_season', '2026-12-05', '2026-12-06T00:00:00Z', 'FUT', 'OK', 20, 10),
		(12, 20262027, 'regular_season', '2026-12-06', '2026-12-07T00:00:00Z', 'FUT', 'OK', 30, 40)`)
	pgExec(t, pool, `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, points, shots_on_goal, toi_seconds) VALUES
		(1, 8001, 10, true, 91, 'C', 2, 0, 2, 5, 1200),
		(1, 8005, 30, false, 15, 'C', 1, 0, 1, 2, 1100),
		(2, 8003, 20, false, 19, 'C', 1, 0, 1, 3, 1100),
		(3, 8001, 10, true, 91, 'C', 1, 0, 1, 4, 1200),
		(3, 8003, 20, false, 19, 'C', 0, 0, 0, 2, 1000)`)
	pgExec(t, pool, `INSERT INTO game_goalie_stats (game_id, player_id, team_id, is_home, sweater_number, starter, decision, shots_against, saves, goals_against, toi_seconds) VALUES
		(1, 8002, 10, true, 31, true, 'L', 30, 28, 2, 3600),
		(2, 8004, 20, false, 35, true, 'W', 25, 24, 1, 3600),
		(3, 8002, 10, true, 31, true, 'W', 20, 19, 1, 3600),
		(3, 8004, 20, false, 35, true, 'L', 22, 20, 2, 3600)`)
	pgExec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES (20262027, '2026-12-01', '2026-12-06')
		ON CONFLICT (id) DO NOTHING`)
	pgExec(t, pool, `INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
		(20262027, 10, 'Club A', 'AAA', 'D', 'D'), (20262027, 20, 'Club B', 'BBB', 'D', 'D'),
		(20262027, 30, 'Club C', 'CCC', 'D', 'D'), (20262027, 40, 'Club D', 'DDD', 'D', 'D')`)
	pgExec(t, pool, `INSERT INTO nhl_day_imports (season, date, importer_version, inputs_hash, input_files) VALUES
		(20262027, '2026-12-01', 1, 'h', 1), (20262027, '2026-12-03', 1, 'h', 1)`)
}

// priorSource reads the season from the database and returns a fixed
// preseason projection instead of generating one; it counts the loads.
type priorSource struct {
	*forecast.PGStore
	prior   projection.Snapshot
	seasons *int
}

func (p priorSource) LoadPrior(context.Context, projection.Config, int) (projection.Snapshot, error) {
	return p.prior, nil
}

func (p priorSource) LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error) {
	*p.seasons++
	return p.PGStore.LoadSeason(ctx, season)
}

func testPrior() projection.Snapshot {
	snapshot := projection.Snapshot{TargetSeason: pgNHLSeason, AsOf: pgDay(1), Config: projection.DefaultConfig()}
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
				projection.StatAssists: 40, projection.StatShotsOnGoal: 250,
			})}
	}
	goalie := func(id, team int64) projection.PlayerProjection {
		return projection.PlayerProjection{PlayerKey: "g", PlayerID: &id, TeamID: &team, Kind: projection.PlayerKindGoalie, Position: "G",
			Values: estimates(map[projection.Stat]float64{
				projection.StatGamesPlayed: 60, projection.StatGamesStarted: 60, projection.StatTOISeconds: 60 * 3600,
				projection.StatShotsAgainst: 60 * 28, projection.StatSaves: 60 * 28 * 0.91, projection.StatWins: 30, projection.StatShutouts: 3,
			})}
	}
	snapshot.Players = []projection.PlayerProjection{skater(8001, clubA), goalie(8002, clubA), skater(8003, clubB), goalie(8004, clubB), skater(8005, clubC)}
	return snapshot
}

type seeded struct {
	service Service
	seasons *int
}

func seed(t *testing.T, scoringType string, dated bool) seeded {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "games", "players", "season_teams", "nhl_day_imports")
	// Other packages delete the season's row, which season_teams would hold.
	t.Cleanup(func() { pgtest.Truncate(t, pool, "season_teams") })
	q := sqlcdb.New(pool)
	seedRules(t, q, scoringType)
	seedLeague(t, pool, dated)
	seedGames(t, pool)
	seasons := 0
	return seeded{service: Service{Queries: q, Forecasts: priorSource{PGStore: forecast.NewPGStore(pool), prior: testPrior(), seasons: &seasons},
		Projection: projection.DefaultConfig()}, seasons: &seasons}
}

// skater is a team's skater totals: goals (all points) and shots.
func skater(g, shots int64) matchupodds.Totals {
	t := goals(g)
	t[matchupodds.Points], t[matchupodds.ShotsOnGoal] = g, shots
	return t
}

func request(perSlot *int) Request {
	return Request{Season: testSeason, LeagueID: testLeagueID, Now: pgNow, MaxGamesPerSlot: perSlot, Draws: pgDraws, Seed: pgSeed}
}

func warningCodes(warnings []Warning) []string {
	var codes []string
	for _, w := range warnings {
		codes = append(codes, w.Code)
	}
	return codes
}

func TestStandingsRebuildsTheSeasonUnderAnExhaustedLimit(t *testing.T) {
	s := seed(t, "roto", true)
	perSlot := 1 // C: 2 games, Util: 1, G: 1

	report, err := s.service.Standings(context.Background(), request(&perSlot))

	require.NoError(t, err)
	assert.Equal(t, "Roto League", report.LeagueName)
	assert.Equal(t, [3]time.Time{pgDay(1), pgDay(6), pgDay(4)}, [3]time.Time{report.SeasonStart, report.SeasonEnd, report.Today})
	assert.Equal(t, pgDay(3), report.CurrentThrough)
	assert.Equal(t, []string{"Alpha", "Beta", "Gamma"}, []string{report.Teams[0].Name, report.Teams[1].Name, report.Teams[2].Name})

	alpha := report.Teams[0]
	// Each goalie's first start uses G's only game: the Dec 3 game is lost.
	assert.Equal(t, plus(skater(3, 9), goalie(1, 0, 28, 30, 2, 3600)), alpha.Current)
	assert.Equal(t, map[string]int64{"C": 2, "Util": 0, "G": 1}, alpha.Used)
	assert.Equal(t, int64(1), alpha.LostGames)
	assert.Equal(t, plus(skater(1, 5), goalie(1, 1, 24, 25, 1, 3600)), report.Teams[1].Current)
	assert.Equal(t, int64(1), report.Teams[1].LostGames)
	gamma := report.Teams[2]
	assert.Equal(t, skater(1, 2), gamma.Current)
	assert.Equal(t, 1, gamma.UnmatchedActive)
	assert.Equal(t, []time.Time{pgDay(3)}, gamma.MissingRosterDays)
	assert.Empty(t, report.MissingDayImports, "Dec 2 has no recorded import but holds a game")
	assert.Empty(t, report.UnfinishedGames)

	odds := report.Odds
	assert.False(t, odds.Settled)
	assert.Equal(t, pgDraws, odds.Draws)
	a := odds.Teams[0]
	assert.Equal(t, TeamCoverage{Starts: 2}, a.Coverage, "Alpha's skater and goalie start on Dec 5")
	assert.Equal(t, 3.0, a.Categories[0].Final.Mean, "C and G are exhausted: Alpha adds nothing")
	// Both Dec 5 starts are lost in every draw where the player dresses:
	// at most 2 per draw, nearly always both.
	assert.LessOrEqual(t, a.LostGames, 2.0)
	assert.InDelta(t, 2.0, a.LostGames, lostGamesDelta)
	assert.Equal(t, PositionGames{Position: "C", Limit: 2, Current: 2, Final: forecast.Distribution{Mean: 2, P10: 2, P50: 2, P90: 2}, Exhausted: 1}, a.Games[0])
	assert.Equal(t, 1.0, a.Games[2].Exhausted)
	for t2, team := range odds.Teams {
		sum := 0.0
		for _, p := range team.Rank {
			sum += p
		}
		assert.InDelta(t, 1.0, sum, probDelta, "team %d", t2)
	}
	assert.Equal(t, TeamCoverage{Starts: 1}, odds.Teams[2].Coverage,
		"Gamma's skater plays Dec 6 for club 30, his club before the cutoff, not Dec 5 for club 20, his club today")
	assert.NotContains(t, warningCodes(report.Warnings), WarnGamesLimit)
	assert.Contains(t, warningCodes(report.Warnings), WarnUnmatchedActive)
	assert.Contains(t, warningCodes(report.Warnings), WarnMissingRosterDays)
	assert.Equal(t, "Alpha Skater", report.Name(101))

	again, err := s.service.Standings(context.Background(), request(&perSlot))
	require.NoError(t, err)
	assert.Equal(t, report.Odds, again.Odds, "the same request and seed give the same odds")
}

func TestStandingsWithoutAStatedLimitCountsEveryGame(t *testing.T) {
	s := seed(t, "roto", true)

	report, err := s.service.Standings(context.Background(), request(nil))

	require.NoError(t, err)
	assert.Equal(t, GamesLimit{Source: LimitUnstated}, report.Rules.GamesLimit)
	alpha := report.Teams[0]
	assert.Equal(t, plus(skater(3, 9), goalie(2, 1, 47, 50, 3, 7200)), alpha.Current)
	assert.Zero(t, alpha.LostGames)
	assert.Contains(t, warningCodes(report.Warnings), WarnGamesLimit)
	assert.Zero(t, report.Odds.Teams[0].LostGames)
	assert.Greater(t, report.Odds.Teams[0].Categories[0].Final.Mean, 3.0, "Alpha's Dec 5 skater start adds goals to the current 3")
	assert.Equal(t, 5, report.Forecast.Players)
}

func TestStandingsOfACompletedSeasonAreFinal(t *testing.T) {
	s := seed(t, "roto", true)
	req := request(nil)
	req.Now = time.Date(2026, 12, 9, 16, 0, 0, 0, time.UTC)

	report, err := s.service.Standings(context.Background(), req)

	require.NoError(t, err)
	assert.False(t, report.Remaining())
	assert.Equal(t, pgDay(6), report.CurrentThrough)
	assert.True(t, report.Odds.Settled)
	assert.Equal(t, 1, report.Odds.Draws)
	assert.Equal(t, forecast.Coverage{}, report.Forecast)
	assert.Zero(t, *s.seasons, "no forecast is loaded")
	// Goals 3/1/1, wins 1/1/0, GAA 1.50/1.50/-, SV% .940/.936/-.
	totals := []float64{report.Odds.Teams[0].CurrentPoints, report.Odds.Teams[1].CurrentPoints, report.Odds.Teams[2].CurrentPoints}
	assert.Equal(t, []float64{3 + 2.5 + 2.5 + 3, 1.5 + 2.5 + 2.5 + 2, 1.5 + 1 + 1 + 1}, totals)
	assert.Equal(t, []float64{1, 0, 0}, report.Odds.Teams[0].Rank)
	assert.Equal(t, []float64{0, 0, 1}, report.Odds.Teams[2].Rank)
	assert.NotContains(t, warningCodes(report.Warnings), WarnRosterStale)
}

func TestBacktestScoresAClockAgainstTheFinalStandings(t *testing.T) {
	s := seed(t, "roto", true)

	got, err := s.service.Backtest(context.Background(), BacktestRequest{Season: testSeason, LeagueID: testLeagueID,
		Now: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC), Clocks: []time.Time{pgNow, pgNow.AddDate(0, 0, 1)}, Draws: pgDraws, Seed: pgSeed})

	require.NoError(t, err)
	assert.True(t, got.Final.Odds.Settled)
	require.Len(t, got.Runs, 2)
	assert.Equal(t, pgDay(4), got.Runs[0].Today)
	require.Len(t, got.Runs[0].Outcomes, 3)
	alpha := got.Runs[0].Outcomes[0]
	assert.Equal(t, teamAlpha, alpha.TeamID)
	assert.Equal(t, Place{}, alpha.Actual, "Alpha finished first")
	assert.Equal(t, 6, got.Calibration.Forecasts)
	for _, run := range got.Runs {
		for k, o := range run.Outcomes {
			assert.Equal(t, Place{Better: k}, o.Current, "team %d holds its final place at either clock", o.TeamID)
			assert.Equal(t, Place{Better: k}, o.Actual, "team %d", o.TeamID)
		}
		assert.Equal(t, []float64{0, 0, 1}, run.Outcomes[2].Forecast, "Gamma cannot catch up")
		assert.InDelta(t, 1.0, run.Outcomes[0].Forecast[0]+run.Outcomes[1].Forecast[0], probDelta, "Alpha or Beta finishes first")
	}
	// Alpha's and Beta's forecasts miss their places by the same share q:
	// each scores RPS q²/2 (two cumulative terms, one off by q), Gamma 0.
	q := alpha.Forecast[1]
	assert.Positive(t, q)
	assert.InDelta(t, q*q/3, got.Calibration.Model.RPS, probDelta)
	assert.Equal(t, Score{}, got.Calibration.Current, "the standings at either clock are the final ones")
	// Uniform: cumulative (1/3, 2/3) against first (5/18), second (1/9) and third (5/18).
	assert.InDelta(t, 2.0/9, got.Calibration.Uniform.RPS, probDelta)
	assert.Equal(t, 1.0, got.Calibration.CoverageNarrow)
	assert.Equal(t, 1.0, got.Calibration.CoverageWide)
	assert.Equal(t, 1, *s.seasons, "the season is loaded once for every clock")

	var b strings.Builder
	require.NoError(t, RenderBacktestMarkdown(&b, got))
	assert.Contains(t, b.String(), "| forecast |")
}

func TestBacktestRefusesASeasonNotOverAndClocksOutsideIt(t *testing.T) {
	s := seed(t, "roto", true)
	base := BacktestRequest{Season: testSeason, LeagueID: testLeagueID, Now: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC),
		Clocks: []time.Time{pgNow}, Draws: pgDraws}

	notOver := base
	notOver.Now = pgNow
	_, err := s.service.Backtest(context.Background(), notOver)
	require.ErrorIs(t, err, ErrSeasonNotOver)

	outside := base
	outside.Clocks = []time.Time{time.Date(2026, 12, 8, 16, 0, 0, 0, time.UTC)}
	_, err = s.service.Backtest(context.Background(), outside)
	require.ErrorIs(t, err, ErrInvalidRequest)

	none := base
	none.Clocks = nil
	_, err = s.service.Backtest(context.Background(), none)
	require.ErrorIs(t, err, ErrInvalidRequest)
}

func TestStandingsRefusals(t *testing.T) {
	t.Run("head-to-head league", func(t *testing.T) {
		s := seed(t, "head", true)
		_, err := s.service.Standings(context.Background(), request(nil))
		require.ErrorIs(t, err, ErrUnsupportedFormat)
	})
	t.Run("no season dates", func(t *testing.T) {
		s := seed(t, "roto", false)
		_, err := s.service.Standings(context.Background(), request(nil))
		require.ErrorIs(t, err, ErrNoSeasonDates)
	})
	t.Run("another season", func(t *testing.T) {
		s := seed(t, "roto", true)
		snapshot := testSnapshot("roto")
		data, err := json.Marshal(snapshot.Rules)
		require.NoError(t, err)
		_, err = s.service.Queries.(*sqlcdb.Queries).UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
			Season: testSeason - 1, LeagueID: testLeagueID, LeagueKey: "465.l.29249", Source: string(draft.SourceYahooAPI),
			SourceSeason: testSeason - 1, SourceLeagueKey: "465.l.29249", FetchedAt: pgtype.Timestamptz{Time: pgDay(1), Valid: true},
			RulesHash: "older", Rules: data,
		})
		require.NoError(t, err)
		req := request(nil)
		req.Season = testSeason - 1
		_, err = s.service.Standings(context.Background(), req)
		require.ErrorIs(t, err, ErrInvalidRequest)
	})
	t.Run("invalid request", func(t *testing.T) {
		s := seed(t, "roto", true)
		negative := -2
		for name, req := range map[string]Request{
			"no league": {Season: testSeason, Now: pgNow, Draws: 1}, "no clock": {Season: testSeason, LeagueID: testLeagueID, Draws: 1},
			"no draws":       {Season: testSeason, LeagueID: testLeagueID, Now: pgNow},
			"too many draws": {Season: testSeason, LeagueID: testLeagueID, Now: pgNow, Draws: forecast.MaxDraws + 1},
			"negative limit": {Season: testSeason, LeagueID: testLeagueID, Now: pgNow, Draws: 1, MaxGamesPerSlot: &negative},
		} {
			_, err := s.service.Standings(context.Background(), req)
			require.ErrorIs(t, err, ErrInvalidRequest, name)
		}
	})
}
