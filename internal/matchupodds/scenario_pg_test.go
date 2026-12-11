package matchupodds

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Scenario players: the pool's unrostered skater 201 (NHL 8005, club 20,
// so games 11 on Dec 5 and 12 on Dec 6) and four unmatched pool players.
const (
	poolSkater     = 201
	poolSkaterNHL  = 8005
	homeSkater     = 101
	homeGoalie     = 102
	awaySkater     = 103
	notOnAnyRoster = 999
)

func seedScenarios(t *testing.T) Service {
	t.Helper()
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "games", "players", "season_teams",
		"nhl_day_imports", "yahoo_league_players")
	q := sqlcdb.New(pool)
	seedOddsRules(t, q, "head")
	seedOddsLeague(t, pool)
	seedOddsMatchup(t, q)
	seedOddsGames(t, pool)
	pgExec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES (8005, 'Pool', 'Skater', 201, 20)`)
	poolRow := `INSERT INTO yahoo_league_players (league_key, season, league_id, game_key, player_id, player_key, full_name, eligible_positions, fetched_at)
		VALUES ('465.l.5621', 2026, $1, 465, $2, $3, $4, $5, '2026-12-01T00:00:00Z')`
	for _, p := range []struct {
		id        int
		name      string
		positions []string
	}{
		{poolSkater, "Pool Skater", []string{"C"}}, {awaySkater, "Away Skater", []string{"C"}},
		{202, "Spare A", []string{"C"}}, {203, "Spare B", []string{"C"}}, {204, "Spare C", []string{"C"}}, {205, "Spare D", []string{"C"}},
	} {
		pgExec(t, pool, poolRow, testLeagueID, p.id, "465.p."+p.name, p.name, p.positions)
	}
	prior := testPrior()
	club := int64(pgClubAway)
	id := int64(poolSkaterNHL)
	pickup := prior.Players[0]
	pickup.PlayerID, pickup.TeamID = &id, &club
	prior.Players = append(prior.Players, pickup)
	return Service{Queries: q, Forecasts: priorSource{PGStore: forecast.NewPGStore(pool), prior: prior}, Projection: projection.DefaultConfig()}
}

func scenarioRequest(scenarios ...Scenario) ScenarioRequest {
	return ScenarioRequest{Request: oddsRequest(), Scenarios: scenarios}
}

func categoryChange(t *testing.T, change OddsChange, statID int) CategoryChange {
	t.Helper()
	for _, c := range change.Categories {
		if c.Category.StatID == statID {
			return c
		}
	}
	require.Failf(t, "no category change", "stat %d", statID)
	return CategoryChange{}
}

func TestScenariosPairEveryScenarioWithTheBaselineDraws(t *testing.T) {
	s := seedScenarios(t)
	req := scenarioRequest(
		Scenario{Name: "pickup", Pickups: []Pickup{{AddYahooPlayerID: poolSkater, From: pgDay(12, 5)}}},
		Scenario{Name: "bench the skater", Bench: []LineupChange{{YahooPlayerID: homeSkater}}},
		Scenario{Name: "no-op bench", Bench: []LineupChange{{YahooPlayerID: homeSkater, Dates: []time.Time{pgDay(12, 4)}}}},
		Scenario{Name: "sit the goalie", Bench: []LineupChange{{YahooPlayerID: homeGoalie, Dates: []time.Time{pgDay(12, 5)}}}},
		Scenario{Name: "start the goalie", Start: []LineupChange{{YahooPlayerID: homeGoalie, Dates: []time.Time{pgDay(12, 5)}}}},
	)

	report, err := s.Scenarios(context.Background(), req)

	require.NoError(t, err)
	require.Len(t, report.Scenarios, 5)
	for _, r := range report.Scenarios {
		assert.True(t, r.Simulated(), "%s: %v", r.Scenario.Name, r.Problems)
		assert.Equal(t, pgDraws, r.Odds.Draws)
	}
	assert.Equal(t, "Pool Skater", report.Name(poolSkater))

	pickup := report.Scenarios[0]
	assert.Equal(t, []Lineup{{Date: pgDay(12, 4)}, {Date: pgDay(12, 5), Started: []int{homeSkater, homeGoalie, poolSkater}},
		{Date: pgDay(12, 6), Started: []int{poolSkater}}}, sortedLineups(pickup.Lineups))
	assert.Equal(t, []string{"adds Pool Skater from 2026-12-05"}, pickup.Notes)
	assert.Equal(t, 4, pickup.Coverage.Starts)
	goals := categoryChange(t, pickup.Change, statGoals)
	assert.LessOrEqual(t, goals.Loss.Delta, 0.0, "an added skater's goals never lose a draw the baseline won")
	assert.GreaterOrEqual(t, goals.Points.Delta, 0.0)

	benched := report.Scenarios[1]
	assert.Equal(t, []Lineup{{Date: pgDay(12, 4)}, {Date: pgDay(12, 5), Started: []int{homeGoalie}}, {Date: pgDay(12, 6)}},
		sortedLineups(benched.Lineups))
	assert.GreaterOrEqual(t, categoryChange(t, benched.Change, statGoals).Loss.Delta, 0.0, "losing a skater's game never wins goals")

	noop := report.Scenarios[2]
	assert.Equal(t, report.Odds, noop.Odds, "benching a player without a game changes no draw")
	assert.Equal(t, Change{}, noop.Change.Points)
	assert.Zero(t, noop.Change.ChangedDraws)
	assert.Equal(t, VerdictNoClearChange, noop.Verdict)
	assert.Equal(t, []string{"Home Skater does not start on those days in the baseline either: benching him changes nothing"}, noop.Notes)
	assert.Empty(t, benched.Notes, "the skater starts on Dec 5 in the baseline")

	sat := report.Scenarios[3]
	assert.Equal(t, 1.0, sat.Odds.Goalies[0].BelowMinimum, "one appearance, under the minimum of 2")
	assert.Equal(t, 1.0, oddsOf(t, sat.Odds, statWins).Loss, "below the minimum loses goalie categories")
	assert.Equal(t, VerdictWorse, sat.Verdict)
	assert.True(t, sat.Change.Points.Material())

	started := report.Scenarios[4]
	assert.Equal(t, report.Odds, started.Odds, "the goalie already starts on Dec 5")
	assert.Equal(t, []string{"Home Goalie already starts on those days in the baseline",
		"Home Goalie on 2026-12-05: his NHL club starts him in 100.0% of draws; the fantasy start adds nothing in the others"},
		started.Notes, "the club's only goalie starts every game")

	again, err := s.Scenarios(context.Background(), req)
	require.NoError(t, err)
	assert.Equal(t, report, again, "the same request and seed give the same report")
}

func TestScenariosBaselineMatchesOddsWithoutPickups(t *testing.T) {
	s := seedScenarios(t)

	report, err := s.Scenarios(context.Background(), scenarioRequest(Scenario{Bench: []LineupChange{{YahooPlayerID: homeSkater}}}))
	require.NoError(t, err)
	odds, err := s.Odds(context.Background(), oddsRequest())
	require.NoError(t, err)

	assert.Equal(t, odds.Odds, report.Odds, "no added player: the forecast and so the draws are Odds'")
	assert.Equal(t, odds.Warnings, report.Warnings)
	assert.Positive(t, report.PointsStdErr)
}

func TestScenariosReportProblemsInsteadOfSimulating(t *testing.T) {
	s := seedScenarios(t)
	spares := []Pickup{{AddYahooPlayerID: 202}, {AddYahooPlayerID: 203}, {AddYahooPlayerID: 204}, {AddYahooPlayerID: 205}, {AddYahooPlayerID: poolSkater}}
	cases := []struct {
		name     string
		scenario Scenario
		problems []string
	}{
		{"rostered elsewhere", Scenario{Pickups: []Pickup{{AddYahooPlayerID: awaySkater}}},
			[]string{"Away Skater is not an unrostered player of the league's pool on its latest imported roster day"}},
		{"unknown player", Scenario{Pickups: []Pickup{{AddYahooPlayerID: notOnAnyRoster}}},
			[]string{"Yahoo player 999 is not an unrostered player of the league's pool on its latest imported roster day"}},
		{"drop not on the roster", Scenario{Pickups: []Pickup{{AddYahooPlayerID: poolSkater, DropYahooPlayerID: awaySkater}}},
			[]string{"claim for Pool Skater (Yahoo 201) not applied: the dropped player (Yahoo 103) is not on the roster"}},
		{"first day in the past", Scenario{Pickups: []Pickup{{AddYahooPlayerID: poolSkater, From: pgDay(12, 3)}}},
			[]string{"adding Pool Skater: first day 2026-12-03 is before today (2026-12-04)"}},
		{"more adds than seats and budget", Scenario{Pickups: spares},
			[]string{"claim for Pool Skater (Yahoo 201) not applied: the active roster would hold 7 players, over its 6 seats",
				"5 add(s), but the team has 4 left"}},
		{"bench a player of another team", Scenario{Bench: []LineupChange{{YahooPlayerID: awaySkater}}},
			[]string{"Away Skater is not on the team's roster or added by the scenario"}},
		{"a day already played", Scenario{Start: []LineupChange{{YahooPlayerID: homeGoalie, Dates: []time.Time{pgDay(12, 3)}}}},
			[]string{"Home Goalie: 2026-12-03 is not a day left in the week (2026-12-04 to 2026-12-06)"}},
		{"benched and started", Scenario{Bench: []LineupChange{{YahooPlayerID: homeGoalie}},
			Start: []LineupChange{{YahooPlayerID: homeGoalie, Dates: []time.Time{pgDay(12, 5)}}}},
			[]string{"Home Goalie is both benched and started on 2026-12-05"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			report, err := s.Scenarios(context.Background(), scenarioRequest(tc.scenario))

			require.NoError(t, err)
			result := report.Scenarios[0]
			assert.Equal(t, tc.problems, result.Problems)
			assert.False(t, result.Simulated())
			assert.Equal(t, Odds{}, result.Odds)
		})
	}
}

func TestScenariosDefaultPickupDayIsTheClaimProcessingDay(t *testing.T) {
	s := seedScenarios(t)
	scenario := Scenario{
		Pickups: []Pickup{{AddYahooPlayerID: poolSkater, DropYahooPlayerID: homeSkater}},
		Start:   []LineupChange{{YahooPlayerID: poolSkater, Dates: []time.Time{pgDay(12, 5)}}},
	}

	report, err := s.Scenarios(context.Background(), scenarioRequest(scenario))

	require.NoError(t, err)
	result := report.Scenarios[0]
	require.True(t, result.Simulated(), "%v", result.Problems)
	assert.Equal(t, []string{
		"adds Pool Skater from 2026-12-06, dropping Home Skater that day",
		"Pool Skater cannot start on 2026-12-05: not on the roster yet (or dropped)",
	}, result.Notes, "a claim made Dec 4 with a 2-day waiver period processes Dec 6")
	assert.Equal(t, []Lineup{{Date: pgDay(12, 4)}, {Date: pgDay(12, 5), Started: []int{homeSkater, homeGoalie}},
		{Date: pgDay(12, 6), Started: []int{poolSkater}}}, sortedLineups(result.Lineups))
}

func TestScenariosRefuseAWeekThatIsOver(t *testing.T) {
	s := seedScenarios(t)
	req := scenarioRequest(Scenario{Bench: []LineupChange{{YahooPlayerID: homeSkater}}})
	req.Week = &Week{OpponentTeamID: teamAway, Start: pgDay(12, 1), End: pgDay(12, 2)}

	_, err := s.Scenarios(context.Background(), req)

	require.ErrorIs(t, err, ErrWeekOver)
}

func TestScenariosRefuseAnInvalidScenarioBeforeLoading(t *testing.T) {
	_, err := Service{}.Scenarios(context.Background(), scenarioRequest(Scenario{Name: "empty"}))

	require.ErrorIs(t, err, ErrInvalidRequest)
}

// sortedLineups orders each day's started players by Yahoo ID.
func sortedLineups(lineups []Lineup) []Lineup {
	out := make([]Lineup, len(lineups))
	for i, l := range lineups {
		out[i] = Lineup{Date: l.Date, Started: slices.Sorted(slices.Values(l.Started))}
	}
	return out
}

func TestStartValuesDoNotDependOnTheRequestSeedOrDraws(t *testing.T) {
	s := seedScenarios(t)
	values := func(draws int, seed uint64) (ValueTable, Odds) {
		req := oddsRequest()
		req.Draws, req.Seed = draws, seed
		c, report, err := s.prepare(context.Background(), req)
		require.NoError(t, err)
		in, rem, err := s.load(context.Background(), c, req, &report, nil)
		require.NoError(t, err)
		odds, err := Simulate(in)
		require.NoError(t, err)
		return rem.values, odds
	}

	valuation, _ := values(ValuationDraws, ValuationSeed)
	other, odds := values(pgDraws, 7)
	_, again := values(pgDraws, 8)

	assert.Equal(t, valuation, other, "the lineups are valued by the valuation forecast")
	assert.NotEqual(t, odds, again, "the outcomes still follow the request's seed")
}

// cancellingSource cancels its context once the season is loaded: the
// last database read before the forecast simulates.
type cancellingSource struct {
	ForecastSource
	cancel context.CancelFunc
}

func (c cancellingSource) LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error) {
	data, err := c.ForecastSource.LoadSeason(ctx, season)
	c.cancel()
	return data, err
}

func TestScenariosStopBeforeSimulatingOnceTheContextEnds(t *testing.T) {
	s := seedScenarios(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Forecasts = cancellingSource{ForecastSource: s.Forecasts, cancel: cancel}
	req := scenarioRequest()
	req.Draws, req.Seed = ValuationDraws, ValuationSeed // the forecast runs once, so no check inside it

	_, err := s.Scenarios(ctx, req)

	require.ErrorIs(t, err, context.Canceled, "no scenario: only the check before the baseline simulation stops it")
}

func TestForecastStopsBeforeTheValuationForecastOnceTheContextEnds(t *testing.T) {
	s := seedScenarios(t)
	req := oddsRequest()
	c, report, err := s.prepare(context.Background(), req)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.Forecasts = cancellingSource{ForecastSource: s.Forecasts, cancel: cancel}

	_, _, err = s.load(ctx, c, req, &report, nil)

	require.ErrorIs(t, err, context.Canceled, "the request's draws differ from the valuation's: a second forecast was due")
}
