//go:build integration

package simulation

// TestIntegrationBaselinePolicies runs the deterministic baseline agents
// through the real workflow, activities and PostgreSQL over a seeded
// small season (no model, no mocked LLM):
//
//   - a mixed pool (best-available, streamer, punt-goalies) completes
//     with no cost, no error row and no refused tool call, the punter
//     never drafts or adds a goalie, scores no W and no GA, and takes the
//     top GA rank and the bottom GAA rank, and the streamer streams;
//   - two pools of holding best-available agents give the same draft,
//     rosters, totals and standings per draft position (the draft order
//     is the only random input such a pool has);
//   - changing box scores from a turn's sim date on changes neither the
//     daily turn's input nor its decisions, while changing an earlier
//     game does change the input; changing every box score of the
//     replayed season leaves the draft candidates as they were.

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/testsuite"
)

const (
	baselineTestSeason      int32 = 20402041
	baselineTestStart             = "2040-11-01"
	baselineTestDays              = 14
	baselineTestOffset      int64 = 3000
	baselineTestDraftRounds       = 8 // 1C+1LW+1RW+2D+1G+2BN
	baselineTestTimeout           = 5 * time.Minute
	// baselineTestCutoffDay is the sim day (0-based) of the
	// future-data check's turn.
	baselineTestCutoffDay = 7
	// baselineTestBoost is what the future-data check adds to box-score
	// counts, far beyond any seeded line.
	baselineTestBoost = 9
)

func TestIntegrationBaselinePolicies(t *testing.T) {
	pgPool := requireIntegrationEnv(t)
	redisClient := connectRedisForTest(t)
	defer redisClient.Close()
	tc, tcCleanup := startTemporalForTest(t)
	defer tcCleanup()
	ctx := context.Background()

	// One game a day among four teams: each team plays about every other
	// day, so the players' games over the next 7 days differ and the
	// streamer has swaps to make.
	cfg := smallSeasonConfig{
		Season: baselineTestSeason, StartDate: baselineTestStart, Days: baselineTestDays,
		GamesPerDay: 1, NumTeams: 4, SkatersPerTeam: 10, GoaliesPerTeam: 2,
		Seed: 20401101, IDOffset: baselineTestOffset,
	}
	const numAgents = 3
	seedSmallSeason(t, ctx, pgPool, cfg, numAgents*baselineTestDraftRounds)
	cleanup := setupIntegrationWorker(t, tc, pgPool, redisClient, nil)
	defer cleanup()

	mixed := runBaselinePool(t, ctx, pgPool, tc, "baseline_mixed",
		[]BaselinePolicy{BaselineBestAvailable, BaselineStreamer, BaselinePuntGoalies})
	assertBaselinePoolClean(t, ctx, pgPool, mixed.poolID)
	assertPuntGoaliesOutcome(t, ctx, pgPool, mixed.poolID, mixed.agents[BaselinePuntGoalies])
	assertStreamerStreamed(t, ctx, pgPool, mixed.poolID, mixed.agents[BaselineStreamer])

	holding := []BaselinePolicy{BaselineBestAvailable, BaselineBestAvailable, BaselineBestAvailable}
	first := runBaselinePool(t, ctx, pgPool, tc, "baseline_repeat_1", holding)
	second := runBaselinePool(t, ctx, pgPool, tc, "baseline_repeat_2", holding)
	assertBaselinePoolClean(t, ctx, pgPool, first.poolID)
	assertBaselinePoolClean(t, ctx, pgPool, second.poolID)
	assert.Equal(t, poolOutcome(t, ctx, pgPool, first.poolID), poolOutcome(t, ctx, pgPool, second.poolID))

	assertNoFutureDataReads(t, ctx, pgPool, mixed)
}

// baselinePool is one pool the test ran: its ID, config and the agent
// of each policy (the last one, for a repeated policy).
type baselinePool struct {
	poolID int32
	config PoolConfig
	agents map[BaselinePolicy]int32
}

func runBaselinePool(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, tc client.Client, name string, policies []BaselinePolicy) baselinePool {
	t.Helper()
	q := sqlcdb.New(pgPool)
	noCap, err := pgconv.NumericFromFloat(0)
	require.NoError(t, err)
	row, err := q.InsertSimPool(ctx, sqlcdb.InsertSimPoolParams{
		Name: name, Season: baselineTestSeason, Status: string(PoolStatusDraft), NumTeams: int32(len(policies)),
		WaiverDays: smallSeasonWaiverDays, DraftRounds: baselineTestDraftRounds, MaxLLMCostUsdPerPool: noCap,
		Categories: []string{"G", "A", "+/-", "PIM", "PPP", "SOG", "W", "GA", "GAA"},
		RosterC:    smallSeasonRosterSpec[SlotC], RosterLW: smallSeasonRosterSpec[SlotLW],
		RosterRW: smallSeasonRosterSpec[SlotRW], RosterD: smallSeasonRosterSpec[SlotD],
		RosterG: smallSeasonRosterSpec[SlotG], RosterBN: smallSeasonRosterSpec[SlotBN],
		StopAfter: StopAfterNever.String(), LineupMode: string(LineupModeAgent), TurnCadence: string(TurnCadenceDaily),
		StartDate: mustPgDate(baselineTestStart),
		EndDate:   mustPgDate(offsetDate(baselineTestStart, baselineTestDays-1)),
	})
	require.NoError(t, err)
	pool := baselinePool{poolID: row.ID, agents: map[BaselinePolicy]int32{}, config: PoolConfig{
		Season: int(baselineTestSeason), NumTeams: len(policies), WaiverDays: smallSeasonWaiverDays,
		DraftRounds: baselineTestDraftRounds, LineupMode: LineupModeAgent, RosterPositions: map[RosterSlot]int{},
	}}
	for slot, n := range smallSeasonRosterSpec {
		pool.config.RosterPositions[slot] = int(n)
	}
	for _, policy := range policies {
		a, err := q.InsertSimAgent(ctx, sqlcdb.InsertSimAgentParams{
			PoolID: row.ID, Provider: ProviderBaseline, Model: string(policy), Strategy: "baseline",
		})
		require.NoError(t, err)
		pool.agents[policy] = a.ID
	}
	runWorkflowToCompletion(t, ctx, tc, row.ID, baselineTestTimeout)
	assertPoolCompleted(t, ctx, pgPool, row.ID)
	return pool
}

// assertBaselinePoolClean: no spend, no error row, every tool call
// accepted by the validators.
func assertBaselinePoolClean(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, poolID int32) {
	t.Helper()
	var cost float64
	var errors, refused int
	require.NoError(t, pgPool.QueryRow(ctx, `
		SELECT p.total_llm_cost_usd::float8,
		       (SELECT count(*) FROM sim_transactions WHERE pool_id = p.id AND type = 'error'),
		       (SELECT count(*) FROM sim_agent_tool_calls c JOIN sim_agent_turns tn ON tn.id = c.turn_id
		         WHERE tn.pool_id = p.id AND c.outcome <> 'accepted')
		FROM sim_pools p WHERE p.id = $1`, poolID).Scan(&cost, &errors, &refused))
	if errors+refused > 0 {
		dumpTurnTelemetry(t, ctx, pgPool, poolID)
	}
	assert.Zero(t, cost)
	assert.Zero(t, errors)
	assert.Zero(t, refused)
}

func assertPuntGoaliesOutcome(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, poolID, agentID int32) {
	t.Helper()
	var goalieMoves int
	require.NoError(t, pgPool.QueryRow(ctx, `
		SELECT count(*) FROM sim_transactions tx JOIN players p ON p.id = tx.player_id
		WHERE tx.pool_id = $1 AND tx.agent_id = $2 AND tx.type IN ('draft_pick', 'add', 'claim') AND p.position = 'G'`,
		poolID, agentID).Scan(&goalieMoves))
	assert.Zero(t, goalieMoves, "the punter drafted or added a goalie")

	rows, err := pgPool.Query(ctx, `
		SELECT category, roto_points::float8 FROM sim_standings
		WHERE pool_id = $1 AND agent_id = $2 AND date = (SELECT max(date) FROM sim_standings WHERE pool_id = $1)
		  AND category IN ('GA', 'GAA')`, poolID, agentID)
	require.NoError(t, err)
	points := map[string]float64{}
	for rows.Next() {
		var category string
		var p float64
		require.NoError(t, rows.Scan(&category, &p))
		points[category] = p
	}
	require.NoError(t, rows.Err())
	assert.Equal(t, map[string]float64{"GA": 3, "GAA": 1}, points,
		"no goalie time: first in GA (the others' goalies concede), last in GAA")

	var wins, goalsAgainst float64
	require.NoError(t, pgPool.QueryRow(ctx, `
		SELECT COALESCE(sum(value) FILTER (WHERE category = 'W'), 0)::float8,
		       COALESCE(sum(value) FILTER (WHERE category = 'GA'), 0)::float8
		FROM sim_agent_totals WHERE pool_id = $1 AND agent_id = $2`, poolID, agentID).Scan(&wins, &goalsAgainst))
	assert.Zero(t, wins)
	assert.Zero(t, goalsAgainst)
}

func assertStreamerStreamed(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, poolID, agentID int32) {
	t.Helper()
	var adds, mostOnADay int
	require.NoError(t, pgPool.QueryRow(ctx, `
		SELECT COALESCE(sum(n), 0)::int, COALESCE(max(n), 0)::int FROM (
		  SELECT count(*) AS n FROM sim_transactions
		  WHERE pool_id = $1 AND agent_id = $2 AND type = 'add' GROUP BY date) per_day`,
		poolID, agentID).Scan(&adds, &mostOnADay))
	assert.Positive(t, adds)
	assert.Equal(t, 1, mostOnADay, "at most one add a turn")
}

// poolOutcome is everything a holding pool produced, keyed by draft
// position instead of agent ID.
func poolOutcome(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, poolID int32) []string {
	t.Helper()
	var out []string
	for _, query := range []string{
		`SELECT 'pick', a.draft_position, tx.round, tx.player_id, '' FROM sim_transactions tx
		   JOIN sim_agents a ON a.id = tx.agent_id WHERE tx.pool_id = $1 AND tx.type = 'draft_pick'`,
		`SELECT 'roster', a.draft_position, 0, r.player_id, r.slot FROM sim_rosters r
		   JOIN sim_agents a ON a.id = r.agent_id WHERE r.pool_id = $1`,
		`SELECT 'total', a.draft_position, 0, 0, s.category || '=' || s.value::text FROM sim_agent_totals s
		   JOIN sim_agents a ON a.id = s.agent_id WHERE s.pool_id = $1`,
		`SELECT 'standing', a.draft_position, 0, 0, s.date::text || ' ' || s.category || '=' || s.roto_points::text
		   FROM sim_standings s JOIN sim_agents a ON a.id = s.agent_id WHERE s.pool_id = $1`,
	} {
		rows, err := pgPool.Query(ctx, query, poolID)
		require.NoError(t, err)
		for rows.Next() {
			var kind, text string
			var position, round int32
			var player int64
			require.NoError(t, rows.Scan(&kind, &position, &round, &player, &text))
			out = append(out, fmt.Sprintf("%s %d %d %d %s", kind, position, round, player, text))
		}
		require.NoError(t, rows.Err())
	}
	slices.Sort(out)
	require.NotEmpty(t, out)
	return out
}

// assertNoFutureDataReads rebuilds the streamer's daily input for one
// day, raises every skater and goalie box score from that day on, and
// rebuilds it: nothing the baseline sees, nor its decisions, may change.
// Raising the earlier games must change the daily input, skaters and
// goalies, so the check can fail. The draft runs before the season's
// first game, so every box score of the replayed season is future data
// to it: once all of them are raised, the draft candidates must still be
// what they were.
func assertNoFutureDataReads(t *testing.T, ctx context.Context, pgPool *pgxpool.Pool, pool baselinePool) {
	t.Helper()
	env := (&testsuite.WorkflowTestSuite{}).NewTestActivityEnvironment()
	acts := &Activities{Queries: sqlcdb.New(pgPool), Tx: NewPgxTransactor(pgPool)}
	env.RegisterActivity(acts.LoadDraftCandidates)
	env.RegisterActivity(acts.BuildFreeAgentPool)
	env.RegisterActivity(acts.BuildManageRosterContext)
	cutoff := offsetDate(baselineTestStart, baselineTestCutoffDay)

	candidates := func() LoadDraftCandidatesResult {
		f, err := env.ExecuteActivity(acts.LoadDraftCandidates, LoadDraftCandidatesInput{Season: baselineTestSeason})
		require.NoError(t, err)
		var out LoadDraftCandidatesResult
		require.NoError(t, f.Get(&out))
		return out
	}
	daily := func() (ManageRosterInput, string) {
		scope := TurnScope{PoolID: pool.poolID, AgentID: pool.agents[BaselineStreamer], SimDate: mustPgDate(cutoff),
			PoolConfig: pool.config, AgentConfig: AgentConfig{Provider: ProviderBaseline, Model: string(BaselineStreamer)}}
		f, err := env.ExecuteActivity(acts.BuildFreeAgentPool, BuildFreeAgentPoolInput{
			PoolID: pool.poolID, Season: baselineTestSeason, SimDate: scope.SimDate, WaiverDays: smallSeasonWaiverDays})
		require.NoError(t, err)
		var fa BuildFreeAgentPoolResult
		require.NoError(t, f.Get(&fa))
		f, err = env.ExecuteActivity(acts.BuildManageRosterContext, BuildManageRosterContextInput{
			TurnScope: scope, FreeAgents: fa.PlayerIDs, LastDay: mustPgDate(offsetDate(baselineTestStart, baselineTestDays-1))})
		require.NoError(t, err)
		var in ManageRosterInput
		require.NoError(t, f.Get(&in))
		rec := &recordingExecutor{results: slices.Repeat([]string{"ok"}, MaxDailyToolRounds)}
		baselineDailyTurn(ctx, &baselineTurn{exec: rec.exec, maxCalls: MaxDailyToolRounds}, BaselineStreamer, in)
		return in, fmt.Sprint(rec.calls)
	}
	boost := func(dateOp string) {
		_, err := pgPool.Exec(ctx, `
			UPDATE game_skater_stats s SET goals = s.goals + $3, assists = s.assists + $3, power_play_points = s.power_play_points + $3
			FROM games g WHERE g.id = s.game_id AND g.season = $1 AND g.game_date `+dateOp+` $2::date`,
			baselineTestSeason, cutoff, baselineTestBoost)
		require.NoError(t, err)
		_, err = pgPool.Exec(ctx, `
			UPDATE game_goalie_stats s SET goals_against = s.goals_against + $3, toi_seconds = s.toi_seconds + $3
			FROM games g WHERE g.id = s.game_id AND g.season = $1 AND g.game_date `+dateOp+` $2::date`,
			baselineTestSeason, cutoff, baselineTestBoost)
		require.NoError(t, err)
	}

	wantCandidates := candidates()
	wantInput, wantCalls := daily()
	require.NotEmpty(t, wantInput.DailyPrompt.TopFreeAgents.Skaters)
	require.NotEmpty(t, wantInput.DailyPrompt.TopFreeAgents.Goalies)

	boost(">=")
	gotInput, gotCalls := daily()
	assert.Equal(t, wantInput, gotInput, "the daily input read games from the sim date on")
	assert.Equal(t, wantCalls, gotCalls)

	boost("<")
	pastInput, _ := daily()
	assert.NotEqual(t, wantInput.DailyPrompt.TopFreeAgents.Skaters, pastInput.DailyPrompt.TopFreeAgents.Skaters,
		"raising earlier skater games must reach the daily input")
	assert.NotEqual(t, wantInput.DailyPrompt.TopFreeAgents.Goalies, pastInput.DailyPrompt.TopFreeAgents.Goalies,
		"raising earlier goalie games must reach the daily input")
	assert.Equal(t, wantCandidates, candidates(), "the draft candidates read the replayed season's box scores")
}
