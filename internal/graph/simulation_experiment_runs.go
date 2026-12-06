package graph

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// loadSimExperimentRuns reads a batch's runs and their attempts (two
// queries), runs in index order, attempts in attempt order.
func (r *Resolver) loadSimExperimentRuns(ctx context.Context, batchID int32) ([]*model.SimExperimentRun, error) {
	runs, err := r.Queries.ListSimExperimentRuns(ctx, batchID)
	if err != nil {
		return nil, fmt.Errorf("list sim experiment runs: %w", err)
	}
	attempts, err := r.Queries.ListSimExperimentAttempts(ctx, batchID)
	if err != nil {
		return nil, fmt.Errorf("list sim experiment attempts: %w", err)
	}
	return decodeExperimentRuns(runs, attempts)
}

// decodeExperimentRuns attaches each attempt to its run; a run's poolId is
// its latest attempt's pool.
func decodeExperimentRuns(runs []sqlcdb.SimExperimentRun, attempts []sqlcdb.ListSimExperimentAttemptsRow) ([]*model.SimExperimentRun, error) {
	byRun := make(map[int32][]*model.SimExperimentAttempt, len(runs))
	for _, a := range attempts {
		cost, err := finiteNumeric(a.PoolCostUsd)
		if err != nil {
			return nil, fmt.Errorf("decode attempt %d of run %d cost: %w", a.Attempt, a.RunID, err)
		}
		byRun[a.RunID] = append(byRun[a.RunID], &model.SimExperimentAttempt{
			Attempt:      int(a.Attempt),
			PoolID:       int(a.PoolID),
			Status:       a.Status,
			Error:        a.Error,
			CostUsd:      cost,
			BuildVersion: a.BuildVersion,
			StartedAt:    formatTimestamp(a.StartedAt),
			FinishedAt:   optionalTimestamp(a.FinishedAt),
		})
	}
	out := make([]*model.SimExperimentRun, 0, len(runs))
	for _, run := range runs {
		history := byRun[run.ID]
		if history == nil {
			history = []*model.SimExperimentAttempt{}
		}
		m := &model.SimExperimentRun{
			ID:             int(run.ID),
			RunIndex:       int(run.RunIndex),
			Season:         int(run.Season),
			Seed:           int(run.Seed),
			DraftRotation:  int(run.DraftRotation),
			Variant:        run.Variant,
			ArmOrder:       append([]string{}, run.ArmOrder...),
			Status:         run.Status,
			Attempts:       int(run.Attempts),
			LastError:      run.LastError,
			AttemptHistory: history,
		}
		if n := len(history); n > 0 {
			pool := history[n-1].PoolID
			m.PoolID = &pool
		}
		out = append(out, m)
	}
	return out, nil
}

// formatTimestamp renders a timestamp as RFC 3339 in UTC; empty when NULL.
func formatTimestamp(ts pgtype.Timestamptz) string {
	if !ts.Valid {
		return ""
	}
	return ts.Time.UTC().Format(time.RFC3339)
}

// optionalTimestamp is formatTimestamp, nil when NULL.
func optionalTimestamp(ts pgtype.Timestamptz) *string {
	if !ts.Valid {
		return nil
	}
	s := formatTimestamp(ts)
	return &s
}

// errNotFinite: a NUMERIC amount that is NaN or does not fit a float64.
var errNotFinite = errors.New("not a finite number")

// finiteNumeric converts an amount, refusing NaN and infinities so a
// corrupt row fails the read instead of rendering a NaN spend.
func finiteNumeric(n pgtype.Numeric) (float64, error) {
	f, err := pgconv.NumericToFloat(n)
	if err != nil {
		return 0, err
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, errNotFinite
	}
	return f, nil
}
