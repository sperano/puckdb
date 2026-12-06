package simreport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ErrBatchNotFound: no batch has the id.
var ErrBatchNotFound = errors.New("simreport: sim experiment batch not found")

// readSnapshot reads every row of one report from one snapshot.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// TxStarter starts the read transaction (a *pgxpool.Pool).
type TxStarter interface {
	BeginTx(ctx context.Context, opts pgx.TxOptions) (pgx.Tx, error)
}

// PGStore loads a batch's report input from PostgreSQL.
type PGStore struct{ db TxStarter }

// NewPGStore returns a PGStore over db.
func NewPGStore(db TxStarter) *PGStore { return &PGStore{db: db} }

// Report loads the batch and builds its report; registeredAt is the
// caller's claimed registration time of the spec (nil = none).
func (s *PGStore) Report(ctx context.Context, batchID int32, registeredAt *time.Time) (Report, error) {
	in, err := s.Load(ctx, batchID)
	if err != nil {
		return Report{}, err
	}
	in.RegisteredAt = registeredAt
	return Build(in)
}

// Load reads one batch's Input in one repeatable-read snapshot.
func (s *PGStore) Load(ctx context.Context, batchID int32) (Input, error) {
	var in Input
	err := pgx.BeginTxFunc(ctx, s.db, readSnapshot, func(tx pgx.Tx) error {
		var err error
		in, err = load(ctx, sqlcdb.New(tx), batchID)
		return err
	})
	return in, err
}

func load(ctx context.Context, q *sqlcdb.Queries, batchID int32) (Input, error) {
	batch, err := q.GetSimExperimentBatch(ctx, batchID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Input{}, fmt.Errorf("%w: %d", ErrBatchNotFound, batchID)
	}
	if err != nil {
		return Input{}, fmt.Errorf("simreport: read batch %d: %w", batchID, err)
	}
	in := Input{Batch: Batch{
		ID: batch.ID, Name: batch.Name, Status: batch.Status, SpecHash: batch.SpecHash,
		SpecVersion: batch.SpecVersion, BuildVersion: batch.BuildVersion, CreatedAt: batch.CreatedAt.Time,
	}}
	if err := json.Unmarshal(batch.Spec, &in.Spec); err != nil {
		return Input{}, fmt.Errorf("simreport: decode batch %d spec: %w", batchID, err)
	}
	if in.Runs, err = loadRuns(ctx, q, batchID); err != nil {
		return Input{}, err
	}
	if err := loadPoolRows(ctx, q, batchID, &in); err != nil {
		return Input{}, err
	}
	return in, nil
}

func loadRuns(ctx context.Context, q *sqlcdb.Queries, batchID int32) ([]Run, error) {
	runs, err := q.ListSimExperimentRuns(ctx, batchID)
	if err != nil {
		return nil, fmt.Errorf("simreport: list runs: %w", err)
	}
	attempts, err := q.ListSimExperimentAttempts(ctx, batchID)
	if err != nil {
		return nil, fmt.Errorf("simreport: list attempts: %w", err)
	}
	byRun := map[int32][]Attempt{}
	for _, a := range attempts {
		cost, err := finite(a.PoolCostUsd)
		if err != nil {
			return nil, fmt.Errorf("simreport: pool %d spend: %w", a.PoolID, err)
		}
		byRun[a.RunID] = append(byRun[a.RunID], Attempt{
			Attempt: a.Attempt, PoolID: a.PoolID, Status: a.Status, BuildVersion: a.BuildVersion, CostUSD: cost,
		})
	}
	out := make([]Run, 0, len(runs))
	for _, r := range runs {
		out = append(out, Run{
			Index: int(r.RunIndex), Season: r.Season, Seed: r.Seed, Rotation: int(r.DraftRotation),
			Variant: r.Variant, ArmOrder: r.ArmOrder, Status: r.Status, LastError: r.LastError,
			Attempts: byRun[r.ID],
		})
	}
	return out, nil
}

// finite decodes a stored spend, refusing NaN and infinities.
func finite(n pgtype.Numeric) (float64, error) {
	f, err := pgconv.NumericToFloat(n)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, fmt.Errorf("not a finite amount: %v", f)
	}
	return f, nil
}

func loadPoolRows(ctx context.Context, q *sqlcdb.Queries, batchID int32, in *Input) error {
	agents, err := q.ListSimReportAgents(ctx, batchID)
	if err != nil {
		return fmt.Errorf("simreport: list agents: %w", err)
	}
	for _, a := range agents {
		in.Agents = append(in.Agents, Agent{
			PoolID: a.PoolID, AgentID: a.AgentID, DraftPosition: int(a.DraftPosition.Int32),
			Provider: a.Provider, Model: a.Model,
		})
	}
	standings, err := q.ListSimReportFinalStandings(ctx, batchID)
	if err != nil {
		return fmt.Errorf("simreport: list final standings: %w", err)
	}
	for _, s := range standings {
		in.Standings = append(in.Standings, Standing{
			PoolID: s.PoolID, AgentID: s.AgentID, FirstDay: s.FirstDay.Time, LastDay: s.LastDay.Time, RotoPoints: s.RotoPoints,
		})
	}
	if in.Turns, err = loadTurns(ctx, q, batchID); err != nil {
		return err
	}
	tools, err := q.ListSimReportToolUsage(ctx, batchID)
	if err != nil {
		return fmt.Errorf("simreport: list tool usage: %w", err)
	}
	for _, t := range tools {
		in.Tools = append(in.Tools, ToolUsage{PoolID: t.PoolID, AgentID: t.AgentID, Tool: t.ToolName, Outcome: t.Outcome, Calls: int(t.Calls)})
	}
	return nil
}

func loadTurns(ctx context.Context, q *sqlcdb.Queries, batchID int32) ([]TurnUsage, error) {
	rows, err := q.ListSimReportTurnUsage(ctx, batchID)
	if err != nil {
		return nil, fmt.Errorf("simreport: list turn usage: %w", err)
	}
	out := make([]TurnUsage, 0, len(rows))
	for _, t := range rows {
		u := TurnUsage{
			PoolID: t.PoolID, AgentID: t.AgentID, Provider: t.Provider, Model: t.Model, Status: t.Status,
			ZeroCost: t.ZeroCost, Turns: int(t.Turns), Rounds: t.Rounds, PromptTokens: t.PromptTokens,
			CompletionTokens: t.CompletionTokens, CacheCreationTokens: t.CacheCreationTokens,
			CacheReadTokens: t.CacheReadTokens, CostUSD: t.CostUSD, LatencyMs: t.LatencyMs,
		}
		if t.FirstDay.Valid {
			u.FirstDay = t.FirstDay.Time
		}
		out = append(out, u)
	}
	return out, nil
}
