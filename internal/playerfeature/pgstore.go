package playerfeature

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// RetainedSnapshotsPerSeason is how many snapshots of a season a build
// keeps, the first in Latest's order, besides the one it stored or reused
// (a backdated build keeps its own); the others are deleted with their
// rows.
const RetainedSnapshotsPerSeason = 5

// ErrNoSnapshot is returned by Latest for a season with no stored snapshot.
var ErrNoSnapshot = errors.New("no player feature snapshot")

// PGStore builds and reads player feature snapshots in PostgreSQL.
type PGStore struct {
	pool *pgxpool.Pool
}

// NewPGStore returns a store over pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{pool: pool}
}

// Snapshot is a stored snapshot.
type Snapshot struct {
	ID         string
	CreatedAt  time.Time
	LastSeenAt time.Time
	Features
}

// BuildResult is the snapshot a build stored or reused.
type BuildResult struct {
	Snapshot
	// Inserted is false when a snapshot with the same identity (season,
	// cutoff, version, input hash) existed: it was reused, not rewritten.
	Inserted bool
}

// Build loads, computes and stores the features of one season up to cutoff.
func (s *PGStore) Build(ctx context.Context, season int, cutoff time.Time) (BuildResult, error) {
	if season <= 0 || cutoff.IsZero() {
		return BuildResult{}, fmt.Errorf("build player features: season %d and a cutoff are required", season)
	}
	in, err := s.Load(ctx, season, cutoff)
	if err != nil {
		return BuildResult{}, err
	}
	features, err := Compute(in)
	if err != nil {
		return BuildResult{}, fmt.Errorf("compute player features of season %d: %w", season, err)
	}
	return s.Store(ctx, features)
}

// Store saves features as a snapshot, or marks the identical stored one as
// seen again, then prunes the season to RetainedSnapshotsPerSeason, plus the
// snapshot it stored or reused, in one transaction holding the season's lock,
// so concurrent stores of a season run one after the other.
func (s *PGStore) Store(ctx context.Context, f Features) (BuildResult, error) {
	var result BuildResult
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		if err := q.LockPlayerFeatureSeason(ctx, int32(f.Season)); err != nil {
			return fmt.Errorf("lock season: %w", err)
		}
		row, err := q.UpsertPlayerFeatureSnapshot(ctx, upsertParams(f))
		if err != nil {
			return fmt.Errorf("upsert snapshot: %w", err)
		}
		if row.Inserted {
			if err := copyLines(ctx, q, row.ID, f); err != nil {
				return err
			}
		}
		if _, err := q.PrunePlayerFeatureSnapshots(ctx, sqlcdb.PrunePlayerFeatureSnapshotsParams{
			Season: int32(f.Season), CurrentID: row.ID, Keep: RetainedSnapshotsPerSeason,
		}); err != nil {
			return fmt.Errorf("prune snapshots: %w", err)
		}
		f.InputRevision = row.InputRevision
		result = BuildResult{Inserted: row.Inserted, Snapshot: Snapshot{
			ID: row.ID.String(), CreatedAt: row.CreatedAt.Time, LastSeenAt: row.LastSeenAt.Time, Features: f,
		}}
		return nil
	})
	if err != nil {
		return BuildResult{}, fmt.Errorf("store player features of season %d: %w", f.Season, err)
	}
	return result, nil
}

func upsertParams(f Features) sqlcdb.UpsertPlayerFeatureSnapshotParams {
	c := f.Coverage
	return sqlcdb.UpsertPlayerFeatureSnapshotParams{
		Season: int32(f.Season), Cutoff: pgDate(f.Cutoff),
		CalculationVersion: f.CalculationVersion, InputHash: f.InputHash,
		FinalGames: int32(c.FinalGames), CompleteGames: int32(c.CompleteGames),
		PartialGames: int32(c.PartialGames), MissingGames: int32(c.MissingGames),
		UnfinishedGames: int32(c.UnfinishedGames), LatestGameDate: pgDate(c.LatestGameDate),
		Skaters: int32(distinctPlayers(len(f.Skaters))), Goalies: int32(distinctPlayers(len(f.Goalies))),
		InputRevision: f.InputRevision,
	}
}

// distinctPlayers counts the players of a line list holding one line per
// window for each player.
func distinctPlayers(lines int) int {
	return lines / len(windows)
}

func copyLines(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, f Features) error {
	skaters := make([]sqlcdb.CopyPlayerFeatureSkaterWindowsParams, len(f.Skaters))
	for i, l := range f.Skaters {
		skaters[i] = skaterParams(id, l)
	}
	if _, err := q.CopyPlayerFeatureSkaterWindows(ctx, skaters); err != nil {
		return fmt.Errorf("copy skater windows: %w", err)
	}
	goalies := make([]sqlcdb.CopyPlayerFeatureGoalieWindowsParams, len(f.Goalies))
	for i, l := range f.Goalies {
		goalies[i] = goalieParams(id, l)
	}
	if _, err := q.CopyPlayerFeatureGoalieWindows(ctx, goalies); err != nil {
		return fmt.Errorf("copy goalie windows: %w", err)
	}
	return nil
}

func skaterParams(id pgtype.UUID, l SkaterLine) sqlcdb.CopyPlayerFeatureSkaterWindowsParams {
	return sqlcdb.CopyPlayerFeatureSkaterWindowsParams{
		SnapshotID: id, PlayerID: l.PlayerID, GameWindow: string(l.Window), TeamID: l.TeamID,
		GamesPlayed: int32(l.GamesPlayed), FirstGameDate: pgDate(l.FirstGameDate),
		LastGameDate: pgDate(l.LastGameDate), TOISeconds: int32(l.TOISeconds),
		Goals: int32(l.Goals), Assists: int32(l.Assists), Points: int32(l.Points),
		PlusMinus: int32(l.PlusMinus), ShotsOnGoal: int32(l.ShotsOnGoal),
		PowerPlayGoals: int32(l.PowerPlayGoals), PowerPlayPoints: int32(l.PowerPlayPoints),
		Hits: int32(l.Hits), BlockedShots: int32(l.BlockedShots), PenaltyMinutes: int32(l.PenaltyMinutes),
	}
}

func goalieParams(id pgtype.UUID, l GoalieLine) sqlcdb.CopyPlayerFeatureGoalieWindowsParams {
	return sqlcdb.CopyPlayerFeatureGoalieWindowsParams{
		SnapshotID: id, PlayerID: l.PlayerID, GameWindow: string(l.Window), TeamID: l.TeamID,
		GamesPlayed: int32(l.GamesPlayed), FirstGameDate: pgDate(l.FirstGameDate),
		LastGameDate: pgDate(l.LastGameDate), GamesStarted: int32(l.GamesStarted),
		TOISeconds: int32(l.TOISeconds), ShotsAgainst: int32(l.ShotsAgainst), Saves: int32(l.Saves),
		GoalsAgainst: int32(l.GoalsAgainst), Wins: int32(l.Wins), Losses: int32(l.Losses),
		OtLosses: int32(l.OvertimeLosses), Shutouts: int32(l.Shutouts),
	}
}
