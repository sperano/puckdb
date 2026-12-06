package weekplan

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/fixtures/pgtest"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	myTeamID    = 3
	otherTeamID = 4
	// Yahoo IDs of the pool besides the scenario's: a player on the other
	// team, one with no projection and one out.
	rosteredID    = 102
	unprojectedID = 203
	outID         = 204
)

var (
	projectionID = uuid.MustParse("00000000-0000-0000-0000-0000000000a1")
	rankingID    = uuid.MustParse("00000000-0000-0000-0000-0000000000b2")
	// planNow is Monday 2026-12-07, 08:00 Pacific.
	planNow = time.Date(2026, 12, 7, 8, 0, 0, 0, pacific)
)

// quarterUncertainty is the quarter player's projection interval fraction.
const quarterUncertainty = 0.375

// fakeRankings serves one read, or err.
type fakeRankings struct {
	read  draftrank.Read
	err   error
	calls int
}

func (f *fakeRankings) Read(context.Context, draftrank.LeagueRef, uuid.UUID) (draftrank.Read, error) {
	f.calls++
	return f.read, f.err
}

// fakeProjections serves one snapshot by ID.
type fakeProjections map[uuid.UUID]projection.Snapshot

func (f fakeProjections) LoadSnapshot(_ context.Context, id uuid.UUID) (projection.Snapshot, error) {
	snapshot, ok := f[id]
	if !ok {
		return projection.Snapshot{}, errors.New("unknown projection snapshot")
	}
	return snapshot, nil
}

func nhlProjection(nhlID int64, perGame float64) projection.PlayerProjection {
	p := goals(perGame)
	p.PlayerID = &nhlID
	return p
}

func servedRanking() *fakeRankings {
	return &fakeRankings{read: draftrank.Read{
		Snapshot: &draftrank.Snapshot{SnapshotInfo: draftrank.SnapshotInfo{ID: rankingID, Meta: draftrank.Meta{
			Projection: draftrank.ProjectionInfo{SnapshotID: projectionID, ModelVersion: "v7",
				AsOf: day(12, 6), DataThrough: day(12, 6)},
		}}},
		Issues: []draftrank.Issue{
			{Code: draftrank.IssueRulesChanged, Message: "rules changed"},
			{Code: draftrank.IssueNewsSourceStale, Message: "news source x was stale"},
		},
	}}
}

func scenarioProjections() fakeProjections {
	return fakeProjections{projectionID: {Config: projection.Config{MaxGames: testSeasonGames}, Players: []projection.PlayerProjection{
		nhlProjection(8101, 1), nhlProjection(8102, 1), nhlProjection(8201, 0.5), uncertain(nhlProjection(8202, 0.25), quarterUncertainty), nhlProjection(8204, 1),
	}}}
}

func uncertain(p projection.PlayerProjection, fraction float64) projection.PlayerProjection {
	p.Uncertainty = fraction
	return p
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	_, err := pool.Exec(context.Background(), sql, args...)
	require.NoError(t, err)
}

func seedRules(t *testing.T, q *sqlcdb.Queries, snapshot draft.RulesSnapshot) {
	t.Helper()
	data, err := json.Marshal(snapshot.Rules)
	require.NoError(t, err)
	_, err = q.UpsertYahooLeagueRuleSnapshot(context.Background(), sqlcdb.UpsertYahooLeagueRuleSnapshotParams{
		Season: 2026, LeagueID: testLeagueID, LeagueKey: testLeagueKey, GameKey: pgtype.Int4{Int32: 465, Valid: true},
		Source: string(draft.SourceYahooAPI), SourceSeason: 2026, SourceLeagueKey: testLeagueKey,
		FetchedAt: pgtype.Timestamptz{Time: day(12, 1), Valid: true}, RulesHash: "seeded-hash", Rules: data,
	})
	require.NoError(t, err)
}

// seedLeague stores the scenario's league: my team rosters the keeper, the
// other team a second center, and the pool adds the half and quarter
// players, one without projection and one out. The keeper and the half
// player play Monday, the quarter player Tuesday.
func seedLeague(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	exec(t, pool, `INSERT INTO yahoo_leagues (id, league_key, name, season) VALUES ($1, $2, 'Plan League', 2026)`, testLeagueID, testLeagueKey)
	exec(t, pool, `INSERT INTO yahoo_teams (league_id, id, team_key, name, number_of_moves) VALUES ($1, $2, $3, 'Mine', 2), ($1, $4, $5, 'Other', 0)`,
		testLeagueID, myTeamID, testLeagueKey+".t.3", otherTeamID, testLeagueKey+".t.4")
	exec(t, pool, `INSERT INTO yahoo_team_rosters (league_id, team_id, date, player_id, selected_position, eligible_positions) VALUES
		($1, $2, '2026-12-07', $3, 'C', '{C}'), ($1, $4, '2026-12-07', $5, 'C', '{C}')`,
		testLeagueID, myTeamID, keeperID, otherTeamID, rosteredID)
	exec(t, pool, `INSERT INTO players (id, first_name, last_name, yahoo_id, team_id) VALUES
		(8101, 'Kay', 'Keeper', 101, 10), (8102, 'Ray', 'Rostered', 102, 10), (8201, 'Hal', 'Half', 201, 20),
		(8202, 'Quinn', 'Quarter', 202, 30), (8203, 'Una', 'Unprojected', 203, 20), (8204, 'Otto', 'Out', 204, 20)`)
	for _, p := range []struct {
		id     int
		name   string
		status string
	}{{keeperID, "Kay Keeper", ""}, {rosteredID, "Ray Rostered", ""}, {halfID, "Hal Half", ""},
		{quarterID, "Quinn Quarter", "DTD"}, {unprojectedID, "Una Unprojected", ""}, {outID, "Otto Out", "O"}} {
		exec(t, pool, `INSERT INTO yahoo_league_players (league_key, season, league_id, game_key, player_id, player_key, full_name, eligible_positions, status, fetched_at)
VALUES ($1, 2026, $2, 465, $3, $4, $5, '{C}', $6, $7)`, testLeagueKey, testLeagueID, p.id, "465.p."+strconv.Itoa(p.id), p.name, p.status, planNow.Add(-time.Hour))
	}
	exec(t, pool, `INSERT INTO games (id, season, game_type, game_date, start_time_utc, game_schedule_state, home_team_id, away_team_id) VALUES
		(1, 20262027, 'regular_season', '2026-12-07', '2026-12-08T01:00:00Z', 'OK', 10, 11),
		(2, 20262027, 'regular_season', '2026-12-07', '2026-12-08T01:00:00Z', 'OK', 20, 21),
		(3, 20262027, 'regular_season', '2026-12-08', '2026-12-09T01:00:00Z', 'OK', 30, 31)`)
	seedSeasonTeams(t, pool)
}

// seedSeasonTeams gives clubs 10 and 30 their abbreviations; club 20 has
// none. The rows are deleted at cleanup: other packages delete seasons,
// which season_teams rows would block.
func seedSeasonTeams(t *testing.T, pool *pgxpool.Pool) {
	t.Helper()
	t.Cleanup(func() {
		exec(t, pool, `DELETE FROM season_teams WHERE season = 20262027`)
		exec(t, pool, `DELETE FROM seasons WHERE id = 20262027`)
	})
	exec(t, pool, `INSERT INTO seasons (id, standings_start, standings_end) VALUES (20262027, '2026-10-07', '2027-04-15')
		ON CONFLICT (id) DO NOTHING`)
	exec(t, pool, `INSERT INTO season_teams (season, team_id, full_name, abbrev, division_name, division_abbrev) VALUES
		(20262027, 10, 'Toronto', 'TOR', 'Atlantic', 'A'), (20262027, 30, 'Boston', 'BOS', 'Atlantic', 'A')`)
}

func openPlanDB(t *testing.T) (*pgxpool.Pool, *sqlcdb.Queries) {
	pool := pgtest.Open(t, "yahoo_league_rule_snapshots", "yahoo_leagues", "yahoo_league_players", "games", "players", "season_teams")
	return pool, sqlcdb.New(pool)
}

func planRequest() Request {
	return Request{Season: 2026, LeagueID: testLeagueID, TeamID: myTeamID, Now: planNow, MaxAdds: planner.MaxSearchAdds, CarryGames: scenarioCarry}
}

func TestPlanRanksOneLeaguesPlansEndToEnd(t *testing.T) {
	pool, q := openPlanDB(t)
	seedRules(t, q, testRules(nil))
	seedLeague(t, pool)
	service := Service{Queries: q, Rankings: servedRanking(), Projections: scenarioProjections()}

	report, err := service.Plan(context.Background(), planRequest())

	require.NoError(t, err)
	assert.Empty(t, report.Blocking)
	assert.Equal(t, testLeagueKey, report.LeagueKey)
	assert.Equal(t, day(12, 7), report.From)
	assert.Equal(t, day(12, 13), report.To, "the window runs to the fantasy week's Sunday")
	assert.Equal(t, day(12, 7), report.RosterDate)
	assert.Equal(t, 2, report.SeasonAdds)
	assert.Equal(t, planner.AddBudget{Remaining: 4, Limited: true}, report.Budget)
	assert.Equal(t, rankingID, report.RankingSnapshot)
	assert.Equal(t, projectionID, report.Projection.SnapshotID)
	assert.Equal(t, day(12, 8), report.ScheduledThrough)
	assert.Equal(t, []int64{10, 20, 30}, report.Schedule.MissingClubs, "the candidates' clubs are loaded too")
	assert.Equal(t, 2, report.Candidates, "the half and quarter players")
	assert.Equal(t, 2, report.NotOffered, "the unprojected and the out player")
	require.Len(t, report.Plans, 2)
	assert.Equal(t, []moveSummary{{Day: day(12, 7), Add: halfID}, {Day: day(12, 8), Add: quarterID, Drop: halfID}}, summarize(report.Plans[0].Plan))
	assert.InDelta(t, 0.75, report.Plans[0].Deltas[0].Delta, 1e-9, "a half and a quarter goal")
	assert.Greater(t, report.Plans[0].Gain, report.Plans[1].Gain)
	assert.InDelta(t, 0.5, report.Plans[1].Deltas[0].Delta, 1e-9)
	assert.Equal(t, []moveSummary{{Day: day(12, 7), Add: halfID}}, summarize(report.Plans[1].Plan))
	assert.Equal(t, Player{Name: "Kay Keeper", Team: "TOR", EligiblePositions: []string{"C"}, Availability: planner.AvailableHealthy,
		Projected: true, OnRoster: true}, report.Players[keeperID])
	assert.Equal(t, Player{Name: "Quinn Quarter", Team: "BOS", EligiblePositions: []string{"C"}, Availability: planner.AvailableDayToDay,
		Projected: true, Uncertainty: quarterUncertainty}, report.Players[quarterID])
	assert.Equal(t, Player{Name: "Hal Half", EligiblePositions: []string{"C"}, Availability: planner.AvailableHealthy,
		Projected: true}, report.Players[halfID], "club 20 has no season_teams row: no abbreviation")
	assert.Contains(t, report.Assumptions, waiverAssumption)
	assert.Equal(t, []Warning{
		{WarnRankingIssue, "NEWS_SOURCE_STALE: news source x was stale"},
		{WarnScheduleMissing, "3 NHL clubs have no cached schedule: their games after 2026-12-08 (the last imported game day) are missing"},
		{WarnUncertainStarts, "day-to-day or unknown status, counted as playing: Quinn Quarter"},
	}, report.Warnings)
}

func TestPlanWaitsForTheWaiverPeriod(t *testing.T) {
	pool, q := openPlanDB(t)
	seedRules(t, q, testRules(map[string]string{"waiver_time": "1", "max_adds": "10", "max_weekly_adds": "4", "min_games_played": "0"}))
	seedLeague(t, pool)
	service := Service{Queries: q, Rankings: servedRanking(), Projections: scenarioProjections()}

	req := planRequest()
	req.CarryGames = 0

	report, err := service.Plan(context.Background(), req)

	require.NoError(t, err)
	require.Len(t, report.Plans, 1, "a claim made Monday processes Tuesday: only the quarter player can start")
	assert.Equal(t, []moveSummary{{Day: day(12, 8), Add: quarterID}}, summarize(report.Plans[0].Plan))
}

func TestPlanReportsABlockedLeagueWithoutReadingTheRanking(t *testing.T) {
	_, q := openPlanDB(t)
	rules := testRules(nil)
	rules.Rules.ScoringType = "point"
	seedRules(t, q, rules)
	rankings := &fakeRankings{err: errors.New("must not be read")}
	service := Service{Queries: q, Rankings: rankings, Projections: fakeProjections{}}

	report, err := service.Plan(context.Background(), planRequest())

	require.NoError(t, err)
	require.NotEmpty(t, report.Blocking)
	assert.Equal(t, planner.RuleScoringType, report.Blocking[0].Rule)
	assert.Empty(t, report.Plans)
	assert.Zero(t, rankings.calls)
}

func TestPlanFailsWithoutAServedProjection(t *testing.T) {
	tests := []struct {
		name     string
		rankings *fakeRankings
		want     string
	}{
		{"never computed", &fakeRankings{err: draftrank.ErrUnknownLeague},
			"league 1001: no draft ranking projection: no draft ranking was ever computed (refreshDraftRankings)"},
		{"no snapshot", &fakeRankings{},
			"league 1001: no draft ranking projection: no draft ranking snapshot is served (refreshDraftRankings)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pool, q := openPlanDB(t)
			seedRules(t, q, testRules(nil))
			seedLeague(t, pool)
			service := Service{Queries: q, Rankings: tt.rankings, Projections: fakeProjections{}}

			_, err := service.Plan(context.Background(), planRequest())

			require.ErrorIs(t, err, ErrNoProjection)
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestPlanRejectsAnInvalidRequestBeforeReading(t *testing.T) {
	service := Service{}
	req := planRequest()
	req.MaxAdds = planner.MaxSearchAdds + 1

	_, err := service.Plan(context.Background(), req)

	require.ErrorIs(t, err, ErrInvalidRequest)
}

func TestPlanFailsOnAWindowBeforeToday(t *testing.T) {
	pool, q := openPlanDB(t)
	seedRules(t, q, testRules(nil))
	seedLeague(t, pool)
	service := Service{Queries: q, Rankings: servedRanking(), Projections: scenarioProjections()}
	req := planRequest()
	req.Now, req.From = planNow.Add(24*time.Hour), day(12, 7)

	_, err := service.Plan(context.Background(), req)

	require.ErrorIs(t, err, planner.ErrInvalidWindow)
}
