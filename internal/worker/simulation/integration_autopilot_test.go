//go:build integration

package simulation

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// autopilotWindowDays is the length of the autopilot pool's window, the
// five seeded game days.
const autopilotWindowDays = 5

// TestIntegrationAutopilotDayLoop runs the whole workflow on an autopilot
// pool whose agents never touch their lineup. Drafted players land on BN;
// the autopilot starts them once their team is known from an earlier box
// score (day 2: the season's first game is day 1, and no earlier season
// is seeded), so day 1 scores nothing and every later day does.
func TestIntegrationAutopilotDayLoop(t *testing.T) {
	pgPool := requireIntegrationEnv(t)
	redisClient := connectRedisForTest(t)
	defer redisClient.Close()
	tc, tcCleanup := startTemporalForTest(t)
	defer tcCleanup()

	ctx := context.Background()
	const testSeason int32 = 20242025
	const firstDay = "2024-10-08"
	secondDay := offsetDate(firstDay, 1)

	playerIDs := seedScenario(t, ctx, pgPool, testSeason)
	poolID, agent1ID, agent2ID := createIntegrationPoolInMode(t, ctx, pgPool, testSeason, 2,
		"integration_test_autopilot", firstDay, offsetDate(firstDay, autopilotWindowDays-1), LineupModeAutopilot)

	// No daily script: every daily turn passes.
	scripts := map[int32]*perAgentScript{
		agent1ID: {teamName: "Alpha", draftPicks: []int64{playerIDs[0]}},
		agent2ID: {teamName: "Bravo", draftPicks: []int64{playerIDs[1]}},
	}
	var offeredSetLineup atomic.Bool
	scripted := perAgentFactory(scripts)
	factory := func(agentID int32, cfg AgentConfig, pcs map[llm.Provider]llm.ProviderConfig, numTeams int) (*Agent, error) {
		agent, err := scripted(agentID, cfg, pcs, numTeams)
		if err != nil {
			return nil, err
		}
		agent.Client = setLineupWatch{next: agent.Client, offered: &offeredSetLineup}
		return agent, nil
	}
	stop := setupIntegrationWorker(t, tc, pgPool, redisClient, factory)
	defer stop()

	runWorkflowToCompletion(t, ctx, tc, poolID, 60*time.Second)

	assertPoolCompleted(t, ctx, pgPool, poolID)
	assertTotalsEqualSumOfDailies(t, ctx, pgPool, poolID)
	assertDailyEqualsSumOfPerPlayer(t, ctx, pgPool, poolID)
	for _, agentID := range []int32{agent1ID, agent2ID} {
		assert.Equal(t, autopilotWindowDays, countPoolRows(t, ctx, pgPool,
			`SELECT count(*) FROM sim_transactions WHERE pool_id = $1 AND agent_id = $2 AND type = 'autopilot_lineup_done'`,
			poolID, agentID), "one autopilot marker per day (agent %d)", agentID)
		require.Equal(t, 1, countPoolRows(t, ctx, pgPool,
			`SELECT count(*) FROM sim_transactions WHERE pool_id = $1 AND agent_id = $2 AND type = 'lineup_set'`,
			poolID, agentID), "exactly one lineup change (agent %d)", agentID)
		var date, reasoning string
		require.NoError(t, pgPool.QueryRow(ctx,
			`SELECT date::text, reasoning FROM sim_transactions
			 WHERE pool_id = $1 AND agent_id = $2 AND type = 'lineup_set'`, poolID, agentID).
			Scan(&date, &reasoning))
		assert.Equal(t, secondDay, date)
		assert.Equal(t, AutopilotLineupReasoning, reasoning)
		assert.Equal(t, 0, countPoolRows(t, ctx, pgPool,
			`SELECT count(*) FROM sim_agent_daily_player_stats WHERE pool_id = $1 AND agent_id = $2 AND date = $3::date`,
			poolID, agentID, firstDay), "nobody starts on day 1 (agent %d)", agentID)
		assert.Equal(t, autopilotWindowDays-1, countPoolRows(t, ctx, pgPool,
			`SELECT count(DISTINCT date) FROM sim_agent_daily_player_stats WHERE pool_id = $1 AND agent_id = $2`,
			poolID, agentID), "the drafted player scores from day 2 on (agent %d)", agentID)
	}
	assert.False(t, offeredSetLineup.Load(), "no turn of an autopilot pool offers set_lineup")
}

// setLineupWatch flags any request offering set_lineup.
type setLineupWatch struct {
	next    llm.Client
	offered *atomic.Bool
}

func (w setLineupWatch) Complete(ctx context.Context, req *llm.Request) (*llm.Response, error) {
	if reqOffersTool(req, ToolSetLineup) {
		w.offered.Store(true)
	}
	return w.next.Complete(ctx, req)
}

func countPoolRows(t *testing.T, ctx context.Context, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	require.NoError(t, pool.QueryRow(ctx, sql, args...).Scan(&n))
	return n
}
