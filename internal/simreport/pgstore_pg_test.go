package simreport

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/fixtures/simfixtures"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pgSeason is the season simfixtures.Seeder.Pool inserts.
const pgSeason = int32(20242025)

var (
	pgDay1 = time.Date(2024, 10, 8, 0, 0, 0, 0, time.UTC)
	pgDay2 = time.Date(2024, 10, 9, 0, 0, 0, 0, time.UTC)
)

type pgBatch struct {
	db       *pgxpool.Pool
	seed     *simfixtures.Seeder
	batchID  int32
	complete int32 // pool of run 0's complete attempt
	failed   int32 // pool of run 1's failed attempt
	agents   [2]int32
}

func int32p(v int32) *int32 { return &v }

// seedPGBatch stores a two-run batch: run 0 complete (pool with two days
// of standings, turns and tool calls), run 1 failed; plus another batch's
// pool, which the report must not read.
func seedPGBatch(t *testing.T) pgBatch {
	t.Helper()
	pool := simfixtures.NewPool(t, simfixtures.NewDatabase(t))
	s := simfixtures.NewSeeder(t, pool)
	b := pgBatch{db: pool, seed: s, complete: s.Pool("lab r0 a1"), failed: s.Pool("lab r1 a1")}
	spec := fixtureSpec()
	spec.Seasons, spec.Seeds = []int32{pgSeason}, []int64{1}
	data, err := json.Marshal(spec)
	require.NoError(t, err)
	require.NoError(t, pool.QueryRow(context.Background(), `INSERT INTO sim_experiment_batches
		(name, status, spec, spec_version, spec_hash, build_version, max_cost_usd, max_cost_usd_per_run,
		 max_concurrent_runs, max_attempts_per_run, created_at)
		VALUES ('lab', 'incomplete', $1, 1, '1:abc', 'api1', 10, 1, 1, 2, '2026-12-06T10:00:00Z') RETURNING id`, data).Scan(&b.batchID))
	s.Exec(`INSERT INTO sim_experiment_runs (batch_id, run_index, season, seed, draft_rotation, variant, arm_order, status, attempts, last_error)
		VALUES ($1, 0, $2, 1, 0, 'default', ARRAY['a','b'], 'complete', 1, ''),
		       ($1, 1, $2, 1, 0, 'research', ARRAY['a','b'], 'failed', 1, 'boom')`, b.batchID, pgSeason)
	s.Exec(`INSERT INTO sim_experiment_attempts (run_id, attempt, pool_id, status, build_version)
		SELECT id, 1, CASE run_index WHEN 0 THEN $2::int ELSE $3::int END,
		       CASE run_index WHEN 0 THEN 'complete' ELSE 'failed' END, 'w1'
		FROM sim_experiment_runs WHERE batch_id = $1`, b.batchID, b.complete, b.failed)
	s.Exec(`UPDATE sim_pools SET total_llm_cost_usd = CASE id WHEN $1::int THEN 0.4 ELSE 0.1 END WHERE id IN ($1, $2)`, b.complete, b.failed)
	for i := range b.agents {
		b.agents[i] = s.Agent(simfixtures.Agent{PoolID: b.complete, Model: fixtureLLMModel, DraftPosition: int32p(int32(i + 1))})
	}
	s.Exec(`INSERT INTO sim_standings (pool_id, date, agent_id, category, value, roto_points) VALUES
		($1, $3, $4, 'G', 1, 1), ($1, $3, $5, 'G', 2, 2),
		($1, $6, $4, 'G', 5, 2), ($1, $6, $4, 'A', 5, 1.5), ($1, $6, $5, 'G', 3, 1), ($1, $6, $5, 'A', 5, 1.5),
		($2, $6, $4, 'G', 9, 9)`, b.complete, b.failed, pgDay1, b.agents[0], b.agents[1], pgDay2)
	day := pgDay1
	turn := s.Turn(simfixtures.Turn{PoolID: b.complete, AgentID: b.agents[1], Phase: "draft", SimDate: &day,
		Status: "ok", Model: fixtureLLMModel, Rounds: 2, CostUSD: "0.25", CompletedAt: pgDay1})
	// Distinct values per column, so a column summed from another fails.
	s.Exec(`UPDATE sim_agent_turns SET prompt_tokens = 101, completion_tokens = 23, cache_creation_tokens = 7,
		cache_read_tokens = 59, latency_ms = 1234 WHERE id = $1`, turn)
	s.Turn(simfixtures.Turn{PoolID: b.complete, AgentID: b.agents[1], Phase: "team_name",
		Status: "errored", Model: fixtureLLMModel, CostUSD: "0", CompletedAt: pgDay1})
	s.ToolCall(simfixtures.ToolCall{TurnID: turn, ToolName: "draft_player", ArgumentsRaw: "{}", Outcome: "accepted"})
	s.ToolCall(simfixtures.ToolCall{TurnID: turn, Sequence: 1, ToolName: "draft_player", ArgumentsRaw: "{}", Outcome: "parse_error"})
	other := s.Pool("other batch")
	otherAgent := s.Agent(simfixtures.Agent{PoolID: other, Model: fixtureLLMModel, DraftPosition: int32p(1)})
	s.Turn(simfixtures.Turn{PoolID: other, AgentID: otherAgent, Phase: "team_name", Status: "ok", Model: fixtureLLMModel, CostUSD: "9", CompletedAt: pgDay1})
	return b
}

func TestPGStoreLoad(t *testing.T) {
	b := seedPGBatch(t)
	in, err := NewPGStore(b.db).Load(context.Background(), b.batchID)
	require.NoError(t, err)

	assert.Equal(t, Batch{ID: b.batchID, Name: "lab", Status: "incomplete", SpecHash: "1:abc", SpecVersion: 1,
		BuildVersion: "api1", CreatedAt: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}, Batch{
		ID: in.Batch.ID, Name: in.Batch.Name, Status: in.Batch.Status, SpecHash: in.Batch.SpecHash,
		SpecVersion: in.Batch.SpecVersion, BuildVersion: in.Batch.BuildVersion, CreatedAt: in.Batch.CreatedAt.UTC()})
	assert.Equal(t, []string{"a", "b"}, armNames(in))
	assert.Equal(t, []Run{
		{Index: 0, Season: pgSeason, Seed: 1, Variant: "default", ArmOrder: []string{"a", "b"}, Status: "complete",
			Attempts: []Attempt{{Attempt: 1, PoolID: b.complete, Status: "complete", BuildVersion: "w1", CostUSD: 0.4}}},
		{Index: 1, Season: pgSeason, Seed: 1, Variant: "research", ArmOrder: []string{"a", "b"}, Status: "failed", LastError: "boom",
			Attempts: []Attempt{{Attempt: 1, PoolID: b.failed, Status: "failed", BuildVersion: "w1", CostUSD: 0.1}}},
	}, in.Runs)
	assert.Equal(t, []Agent{
		{PoolID: b.complete, AgentID: b.agents[0], DraftPosition: 1, Provider: "anthropic", Model: fixtureLLMModel},
		{PoolID: b.complete, AgentID: b.agents[1], DraftPosition: 2, Provider: "anthropic", Model: fixtureLLMModel},
	}, in.Agents)
	// Last day only: a = 2 + 1.5, b = 1 + 1.5; the failed pool's one day.
	assert.Equal(t, []Standing{
		{PoolID: b.complete, AgentID: b.agents[0], FirstDay: pgDay1, LastDay: pgDay2, RotoPoints: 3.5},
		{PoolID: b.complete, AgentID: b.agents[1], FirstDay: pgDay1, LastDay: pgDay2, RotoPoints: 2.5},
		{PoolID: b.failed, AgentID: b.agents[0], FirstDay: pgDay2, LastDay: pgDay2, RotoPoints: 9},
	}, in.Standings)
	assert.Equal(t, []TurnUsage{
		{PoolID: b.complete, AgentID: b.agents[1], Provider: "anthropic", Model: fixtureLLMModel, Status: "errored",
			ZeroCost: true, Turns: 1},
		{PoolID: b.complete, AgentID: b.agents[1], Provider: "anthropic", Model: fixtureLLMModel, Status: "ok",
			Turns: 1, Rounds: 2, PromptTokens: 101, CompletionTokens: 23, CacheCreationTokens: 7, CacheReadTokens: 59,
			CostUSD: 0.25, LatencyMs: 1234, FirstDay: pgDay1},
	}, in.Turns)
	assert.Equal(t, []ToolUsage{
		{PoolID: b.complete, AgentID: b.agents[1], Tool: "draft_player", Outcome: "accepted", Calls: 1},
		{PoolID: b.complete, AgentID: b.agents[1], Tool: "draft_player", Outcome: "parse_error", Calls: 1},
	}, in.Tools)
}

func TestPGStoreReport(t *testing.T) {
	b := seedPGBatch(t)
	reg := time.Date(2024, 10, 1, 0, 0, 0, 0, time.UTC)
	rep, err := NewPGStore(b.db).Report(context.Background(), b.batchID, &reg)
	require.NoError(t, err)
	assert.Equal(t, 1, rep.Runs.Results)
	assert.InDelta(t, 3.5, rep.Outcomes[0].Points.Mean, floatTolerance)
	assert.InDelta(t, 0.5, rep.Costs.TotalSpendUSD, floatTolerance)
	assert.Equal(t, ReferenceRegistered, rep.Leakage.ReferenceSource)
	assert.False(t, rep.Leakage.Retrospective)

	_, err = NewPGStore(b.db).Report(context.Background(), b.batchID+100, nil)
	assert.True(t, errors.Is(err, ErrBatchNotFound), "got %v", err)
}
