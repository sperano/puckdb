package usagealert

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagechange"
	"github.com/sperano/puckdb/internal/usagefeature"
)

// PGStore builds, stores and reads usage alert snapshots in PostgreSQL.
type PGStore struct {
	pool   *pgxpool.Pool
	inputs *usagefeature.PGStore
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool, inputs: usagefeature.NewPGStore(pool)}
}

// BuildResult is the snapshot a build stored or reused.
type BuildResult struct {
	Snapshot
	// Inserted is false when a snapshot with the same identity (season,
	// cutoff, version, content hash) existed: it was reused, not rewritten.
	Inserted bool
}

// Build loads one season's usage inputs up to cutoff, detects its changes
// with the default thresholds and stores the alerts.
func (s *PGStore) Build(ctx context.Context, season int, cutoff time.Time) (BuildResult, error) {
	if season <= 0 || cutoff.IsZero() {
		return BuildResult{}, fmt.Errorf("build usage alerts: season %d and a cutoff are required", season)
	}
	in, err := s.inputs.Load(ctx, season, cutoff)
	if err != nil {
		return BuildResult{}, err
	}
	series, err := usagefeature.ExtractSeries(in)
	if err != nil {
		return BuildResult{}, fmt.Errorf("usage series of season %d: %w", season, err)
	}
	set, err := Compute(series, in.InputRevision, usagechange.DefaultConfig())
	if err != nil {
		return BuildResult{}, fmt.Errorf("usage alerts of season %d: %w", season, err)
	}
	return s.Store(ctx, set)
}

// Store saves set as a snapshot, or marks the identical stored one as seen
// again, then prunes the season to RetainedSnapshotsPerSeason plus the
// snapshot it stored or reused, in one transaction holding the season's
// lock, so concurrent stores of a season run one after the other.
func (s *PGStore) Store(ctx context.Context, set Set) (BuildResult, error) {
	params, err := upsertParams(set)
	if err != nil {
		return BuildResult{}, err
	}
	var result BuildResult
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		if err := q.LockUsageAlertSeason(ctx, int32(set.Season)); err != nil {
			return fmt.Errorf("lock season: %w", err)
		}
		row, err := q.UpsertUsageAlertSnapshot(ctx, params)
		if err != nil {
			return fmt.Errorf("upsert snapshot: %w", err)
		}
		if row.Inserted {
			if err := copyRows(ctx, q, row.ID, set); err != nil {
				return err
			}
		}
		if _, err := q.PruneUsageAlertSnapshots(ctx, sqlcdb.PruneUsageAlertSnapshotsParams{
			Season: int32(set.Season), CurrentID: row.ID, Keep: RetainedSnapshotsPerSeason,
		}); err != nil {
			return fmt.Errorf("prune snapshots: %w", err)
		}
		set.InputRevision = row.InputRevision
		result = BuildResult{Inserted: row.Inserted, Snapshot: Snapshot{
			ID: row.ID.String(), CreatedAt: row.CreatedAt.Time, LastSeenAt: row.LastSeenAt.Time, Set: set,
		}}
		return nil
	})
	if err != nil {
		return BuildResult{}, fmt.Errorf("store usage alerts of season %d: %w", set.Season, err)
	}
	return result, nil
}

func upsertParams(set Set) (sqlcdb.UpsertUsageAlertSnapshotParams, error) {
	if set.ContentHash == "" {
		return sqlcdb.UpsertUsageAlertSnapshotParams{}, fmt.Errorf("store usage alerts of season %d: no content hash", set.Season)
	}
	statuses, err := json.Marshal(set.Coverage.Statuses)
	if err != nil {
		return sqlcdb.UpsertUsageAlertSnapshotParams{}, fmt.Errorf("encode status counts: %w", err)
	}
	c := set.Coverage
	return sqlcdb.UpsertUsageAlertSnapshotParams{
		Season: int32(set.Season), Cutoff: pgDate(set.Cutoff),
		CalculationVersion: set.CalculationVersion, FeatureVersion: set.FeatureVersion,
		DetectionVersion: set.DetectionVersion, ContentHash: set.ContentHash,
		FinalGames: int32(c.FinalGames), ShiftChartGames: int32(c.ShiftChartGames),
		PlayByPlayGames: int32(c.PlayByPlayGames), LogsImportedGames: int32(c.LogsImportedGames),
		LogsMissingGames: int32(c.LogsMissingGames), LogsUnverifiableGames: int32(c.LogsUnverifiableGames),
		LatestGameDate: pgDate(c.LatestGameDate), Skaters: int32(c.Skaters), Goalies: int32(c.Goalies),
		Alerts: int32(len(set.Alerts)), StatusCounts: statuses, InputRevision: set.InputRevision,
	}, nil
}

func copyRows(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, set Set) error {
	players := make([]sqlcdb.CopyUsageAlertPlayersParams, len(set.Players))
	for i, p := range set.Players {
		statuses, err := json.Marshal(p.Metrics)
		if err != nil {
			return fmt.Errorf("encode player %d statuses: %w", p.PlayerID, err)
		}
		players[i] = sqlcdb.CopyUsageAlertPlayersParams{
			SnapshotID: id, PlayerID: p.PlayerID, Role: string(p.Role), TeamID: p.TeamID, MetricStatuses: statuses,
		}
	}
	if _, err := q.CopyUsageAlertPlayers(ctx, players); err != nil {
		return fmt.Errorf("copy players: %w", err)
	}
	alerts := make([]sqlcdb.CopyUsageAlertsParams, len(set.Alerts))
	for i, a := range set.Alerts {
		params, err := alertParams(id, a)
		if err != nil {
			return err
		}
		alerts[i] = params
	}
	if _, err := q.CopyUsageAlerts(ctx, alerts); err != nil {
		return fmt.Errorf("copy alerts: %w", err)
	}
	return nil
}

func alertParams(id pgtype.UUID, a Alert) (sqlcdb.CopyUsageAlertsParams, error) {
	j := toAlertJSON(a)
	var columns [4][]byte
	for i, v := range []any{j.Baseline, j.Recent, j.Break, j.Evidence} {
		data, err := json.Marshal(v)
		if err != nil {
			return sqlcdb.CopyUsageAlertsParams{}, fmt.Errorf("encode alert of player %d %s: %w", a.PlayerID, a.Metric, err)
		}
		columns[i] = data
	}
	if j.Break == nil {
		columns[2] = nil // SQL NULL, not the JSON null
	}
	return sqlcdb.CopyUsageAlertsParams{
		SnapshotID: id, PlayerID: a.PlayerID, Role: string(a.Role), Metric: string(a.Metric),
		Rank: int32(a.Rank), TeamID: a.TeamID, Category: string(a.Category), Direction: string(a.Direction),
		Baseline: columns[0], Recent: columns[1], Delta: a.Delta, StdErr: a.StdErr, Z: a.Z,
		CiLow: a.CILow, CiHigh: a.CIHigh, SupportingGames: int32(a.SupportingGames),
		GamesWithValue: int32(a.GamesWithValue), RegimeBreak: columns[2], Evidence: columns[3],
		ExpiresOn: pgDate(a.ExpiresOn),
	}, nil
}

func pgDate(t time.Time) pgtype.Date {
	if t.IsZero() {
		return pgtype.Date{}
	}
	return pgtype.Date{Time: dateOnly(t), Valid: true}
}
