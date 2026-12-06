package simulation

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"go.temporal.io/sdk/activity"
)

// StartExperimentAttemptInput names the attempt to start.
type StartExperimentAttemptInput struct {
	BatchID int32 `json:"batch_id"`
	RunID   int32 `json:"run_id"`
	Attempt int32 `json:"attempt"`
}

// StartExperimentAttempt creates the pool of one run attempt: the
// sim_pools row (seeded, the per-run cap as its cost cap), its agents in
// the run's draft order, the attempt row and the run's new attempt count,
// in one transaction under the run row lock. Idempotent: a retry, or an
// overlapping attempt, finding the attempt already created returns its
// pool. The caller starts the pool's workflow.
func (a *ExperimentActivities) StartExperimentAttempt(ctx context.Context, in StartExperimentAttemptInput) (int32, error) {
	var poolID int32
	err := a.Tx.InTx(ctx, func(q ExperimentQueries) error {
		run, err := q.LockSimExperimentRun(ctx, in.RunID)
		if err != nil {
			return fmt.Errorf("simulation: lock experiment run %d: %w", in.RunID, err)
		}
		if run.BatchID != in.BatchID {
			return nonRetryable(errTypeForeignRun, fmt.Errorf("simulation: run %d is not in batch %d", in.RunID, in.BatchID))
		}
		switch run.Attempts {
		case in.Attempt:
			att, err := q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: in.RunID, Attempt: in.Attempt})
			if err != nil {
				return fmt.Errorf("simulation: read existing attempt: %w", err)
			}
			poolID = att.PoolID
			return nil
		case in.Attempt - 1:
		default:
			return nonRetryable(errTypePlanConflict, fmt.Errorf("%w: run %d has %d attempts, asked to start attempt %d", errStalePlan, in.RunID, run.Attempts, in.Attempt))
		}
		poolID, err = a.createAttemptPool(ctx, q, run, in.Attempt)
		return err
	})
	if err == nil {
		activity.GetLogger(ctx).Info("Experiment attempt started", "batch_id", in.BatchID,
			"run_id", in.RunID, "attempt", in.Attempt, "pool_id", poolID)
	}
	return poolID, err
}

// createAttemptPool inserts the attempt's pool, agents and attempt row.
func (a *ExperimentActivities) createAttemptPool(ctx context.Context, q ExperimentQueries, run sqlcdb.SimExperimentRun, attempt int32) (int32, error) {
	batch, err := q.GetSimExperimentBatch(ctx, run.BatchID)
	if err != nil {
		return 0, fmt.Errorf("simulation: get experiment batch %d: %w", run.BatchID, err)
	}
	if int(attempt) > int(batch.MaxAttemptsPerRun) {
		return 0, nonRetryable(errTypePlanConflict, fmt.Errorf("simulation: run %d attempt %d exceeds max %d", run.ID, attempt, batch.MaxAttemptsPerRun))
	}
	var spec ExperimentSpec
	if err := json.Unmarshal(batch.Spec, &spec); err != nil {
		return 0, nonRetryable(errTypeInvalidSpec, fmt.Errorf("simulation: decode experiment spec: %w", err))
	}
	params, err := experimentPoolParams(spec, batch, run, attempt)
	if err != nil {
		return 0, nonRetryable(errTypeInvalidSpec, err)
	}
	pool, err := q.InsertSimPool(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("simulation: insert experiment pool: %w", err)
	}
	if err := insertArmAgents(ctx, q, spec, pool.ID, run.ArmOrder); err != nil {
		return 0, err
	}
	if err := q.InsertSimExperimentAttempt(ctx, sqlcdb.InsertSimExperimentAttemptParams{
		RunID: run.ID, Attempt: attempt, PoolID: pool.ID, BuildVersion: a.BuildVersion,
	}); err != nil {
		return 0, fmt.Errorf("simulation: insert experiment attempt: %w", err)
	}
	if err := q.StartSimExperimentRun(ctx, sqlcdb.StartSimExperimentRunParams{ID: run.ID, Attempts: attempt}); err != nil {
		return 0, fmt.Errorf("simulation: mark run %d running: %w", run.ID, err)
	}
	return pool.ID, nil
}

// experimentPoolName is the pool name of one attempt, unique per batch.
func experimentPoolName(batchName string, run sqlcdb.SimExperimentRun, attempt int32) string {
	return fmt.Sprintf("%s run %d (%s, season %d, seed %d, rotation %d, attempt %d)",
		batchName, run.RunIndex, run.Variant, run.Season, run.Seed, run.DraftRotation, attempt)
}

// experimentPoolParams builds the sim_pools row of one attempt: the
// spec's pool with the run's variant applied, the run's season and seed,
// the per-run cap as the pool's cost cap and the season's window, capped
// by the spec's MaxSeasonDays.
func experimentPoolParams(spec ExperimentSpec, batch sqlcdb.SimExperimentBatch, run sqlcdb.SimExperimentRun, attempt int32) (sqlcdb.InsertSimPoolParams, error) {
	variant, err := spec.Variant(run.Variant)
	if err != nil {
		return sqlcdb.InsertSimPoolParams{}, err
	}
	p := spec.Pool
	r := p.RosterPositions
	return sqlcdb.InsertSimPoolParams{
		Name:                 experimentPoolName(batch.Name, run, attempt),
		Season:               run.Season,
		Status:               string(PoolStatusDraft),
		NumTeams:             int32(len(run.ArmOrder)),
		WaiverDays:           int32(p.WaiverDays),
		DraftRounds:          int32(p.DraftRounds),
		MaxLLMCostUsdPerPool: batch.MaxCostUsdPerRun,
		Categories:           append([]string(nil), p.Categories...),
		RosterC:              int32(r[SlotC]),
		RosterLW:             int32(r[SlotLW]),
		RosterRW:             int32(r[SlotRW]),
		RosterD:              int32(r[SlotD]),
		RosterG:              int32(r[SlotG]),
		RosterUtil:           int32(r[SlotUtil]),
		RosterBN:             int32(r[SlotBN]),
		RosterIR:             int32(r[SlotIR]),
		StopAfter:            p.StopAfter.String(),
		MaxSeasonDays:        int32(p.MaxSeasonDays),
		LineupMode:           string(variant.LineupMode),
		TurnCadence:          string(variant.TurnCadence),
		ResearchTools:        variant.ResearchTools,
		Seed:                 pgtype.Int8{Int64: run.Seed, Valid: true},
	}, nil
}

// insertArmAgents inserts one agent per arm, draft_position = its place in
// armOrder (1-based).
func insertArmAgents(ctx context.Context, q ExperimentQueries, spec ExperimentSpec, poolID int32, armOrder []string) error {
	for i, name := range armOrder {
		arm, err := spec.Arm(name)
		if err != nil {
			return nonRetryable(errTypeInvalidSpec, err)
		}
		var temperature pgtype.Numeric
		if arm.Agent.Temperature != nil {
			if temperature, err = pgconv.NumericFromFloat(*arm.Agent.Temperature); err != nil {
				return nonRetryable(errTypeInvalidSpec, fmt.Errorf("simulation: encode arm %q temperature: %w", name, err))
			}
		}
		if _, err := q.InsertSimExperimentAgent(ctx, sqlcdb.InsertSimExperimentAgentParams{
			PoolID:         poolID,
			Provider:       strings.ToLower(arm.Agent.Provider),
			Model:          arm.Agent.Model,
			Strategy:       arm.Agent.Strategy,
			TimeoutSeconds: int32(arm.Agent.TimeoutSeconds),
			Temperature:    temperature,
			APIBase:        arm.Agent.APIBase,
			MaxTokens:      int32(arm.Agent.MaxTokens),
			DraftPosition:  pgtype.Int4{Int32: int32(i + 1), Valid: true},
		}); err != nil {
			return fmt.Errorf("simulation: insert arm %q agent: %w", name, err)
		}
	}
	return nil
}

// FinishExperimentAttemptInput reports how an attempt's pool workflow
// ended.
type FinishExperimentAttemptInput struct {
	RunID   int32 `json:"run_id"`
	Attempt int32 `json:"attempt"`
	// ChildError is the pool workflow's error text, empty on success.
	ChildError string `json:"child_error,omitempty"`
	// NotStarted: the batch was cancelled after the pool was created and
	// before its workflow started; the pool is marked cancelled.
	NotStarted bool `json:"not_started,omitempty"`
}

// FinishExperimentAttemptResult is the attempt's recorded outcome.
type FinishExperimentAttemptResult struct {
	Status  ExperimentRunStatus `json:"status"`
	CostUSD float64             `json:"cost_usd"`
}

// FinishExperimentAttempt records an attempt's outcome from its pool's
// status (classifyAttempt) and its spend, and copies it to the run.
// Idempotent: an attempt already finished returns what was recorded.
func (a *ExperimentActivities) FinishExperimentAttempt(ctx context.Context, in FinishExperimentAttemptInput) (FinishExperimentAttemptResult, error) {
	var res FinishExperimentAttemptResult
	err := a.Tx.InTx(ctx, func(q ExperimentQueries) error {
		if _, err := q.LockSimExperimentRun(ctx, in.RunID); err != nil {
			return fmt.Errorf("simulation: lock experiment run %d: %w", in.RunID, err)
		}
		att, err := q.GetSimExperimentAttempt(ctx, sqlcdb.GetSimExperimentAttemptParams{RunID: in.RunID, Attempt: in.Attempt})
		if err != nil {
			return fmt.Errorf("simulation: get attempt %d of run %d: %w", in.Attempt, in.RunID, err)
		}
		if ExperimentRunStatus(att.Status) != ExperimentRunRunning {
			res.Status = ExperimentRunStatus(att.Status)
			res.CostUSD, err = pgconv.NumericToFloat(att.CostUSD)
			return err
		}
		poolStatus, childErr := PoolStatus(att.PoolStatus), in.ChildError
		if in.NotStarted {
			if err := q.UpdateSimPoolStatus(ctx, sqlcdb.UpdateSimPoolStatusParams{ID: att.PoolID, Status: string(PoolStatusCancelled)}); err != nil {
				return fmt.Errorf("simulation: cancel unstarted pool %d: %w", att.PoolID, err)
			}
			poolStatus, childErr = PoolStatusCancelled, attemptErrNotStarted
		}
		status, errText := classifyAttempt(poolStatus, childErr)
		if err := recordAttemptEnd(ctx, q, att, status, errText); err != nil {
			return err
		}
		res.Status = status
		res.CostUSD, err = pgconv.NumericToFloat(att.PoolCostUsd)
		return err
	})
	if err == nil {
		activity.GetLogger(ctx).Info("Experiment attempt finished", "run_id", in.RunID,
			"attempt", in.Attempt, "status", string(res.Status), "cost_usd", res.CostUSD)
	}
	return res, err
}
