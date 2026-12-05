package playerfeature

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// Latest reads the season's snapshot with the latest cutoff and, among
// those, the greatest last_seen_at (the last one built or rebuilt), with its
// lines in Compute's order; ErrNoSnapshot when there is none.
func (s *PGStore) Latest(ctx context.Context, season int) (Snapshot, error) {
	var snap Snapshot
	err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, func(tx pgx.Tx) error {
		q := sqlcdb.New(tx)
		row, err := q.GetLatestPlayerFeatureSnapshot(ctx, int32(season))
		if err != nil {
			return err
		}
		snap = snapshotFromRow(row)
		return readLines(ctx, q, row.ID, nil, &snap.Features)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, fmt.Errorf("season %d: %w", season, ErrNoSnapshot)
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("read player features of season %d: %w", season, err)
	}
	return snap, nil
}

func snapshotFromRow(r sqlcdb.PlayerFeatureSnapshot) Snapshot {
	return Snapshot{
		ID: r.ID.String(), CreatedAt: r.CreatedAt.Time, LastSeenAt: r.LastSeenAt.Time,
		Features: Features{
			Season: int(r.Season), Cutoff: r.Cutoff.Time,
			CalculationVersion: r.CalculationVersion, InputHash: r.InputHash, InputRevision: r.InputRevision,
			Coverage: Coverage{
				FinalGames: int(r.FinalGames), CompleteGames: int(r.CompleteGames),
				PartialGames: int(r.PartialGames), MissingGames: int(r.MissingGames),
				UnfinishedGames: int(r.UnfinishedGames), LatestGameDate: r.LatestGameDate.Time,
			},
		},
	}
}

// readLines reads the snapshot's lines of players (nil: every player) into f.
func readLines(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, players []int64, f *Features) error {
	var err error
	if f.Skaters, err = readSkaters(ctx, q, id, players); err != nil {
		return err
	}
	f.Goalies, err = readGoalies(ctx, q, id, players)
	return err
}

func readSkaters(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, players []int64) ([]SkaterLine, error) {
	rows, err := q.ListPlayerFeatureSkaterWindows(ctx, sqlcdb.ListPlayerFeatureSkaterWindowsParams{
		SnapshotID: id, PlayerIds: players,
	})
	if err != nil {
		return nil, fmt.Errorf("list skater windows: %w", err)
	}
	lines := make([]SkaterLine, len(rows))
	for i, r := range rows {
		lines[i] = SkaterLine{
			PlayerID: r.PlayerID,
			Span: Span{
				Window: Window(r.GameWindow), TeamID: r.TeamID, GamesPlayed: int(r.GamesPlayed),
				FirstGameDate: r.FirstGameDate.Time, LastGameDate: r.LastGameDate.Time,
			},
			TOISeconds: int(r.TOISeconds), Goals: int(r.Goals), Assists: int(r.Assists),
			Points: int(r.Points), PlusMinus: int(r.PlusMinus), ShotsOnGoal: int(r.ShotsOnGoal),
			PowerPlayGoals: int(r.PowerPlayGoals), PowerPlayPoints: int(r.PowerPlayPoints),
			Hits: int(r.Hits), BlockedShots: int(r.BlockedShots), PenaltyMinutes: int(r.PenaltyMinutes),
		}
	}
	sortLines(lines, func(l SkaterLine) (int64, Window) { return l.PlayerID, l.Window })
	return lines, nil
}

func readGoalies(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, players []int64) ([]GoalieLine, error) {
	rows, err := q.ListPlayerFeatureGoalieWindows(ctx, sqlcdb.ListPlayerFeatureGoalieWindowsParams{
		SnapshotID: id, PlayerIds: players,
	})
	if err != nil {
		return nil, fmt.Errorf("list goalie windows: %w", err)
	}
	lines := make([]GoalieLine, len(rows))
	for i, r := range rows {
		lines[i] = GoalieLine{
			PlayerID: r.PlayerID,
			Span: Span{
				Window: Window(r.GameWindow), TeamID: r.TeamID, GamesPlayed: int(r.GamesPlayed),
				FirstGameDate: r.FirstGameDate.Time, LastGameDate: r.LastGameDate.Time,
			},
			GamesStarted: int(r.GamesStarted), TOISeconds: int(r.TOISeconds),
			ShotsAgainst: int(r.ShotsAgainst), Saves: int(r.Saves), GoalsAgainst: int(r.GoalsAgainst),
			Wins: int(r.Wins), Losses: int(r.Losses), OvertimeLosses: int(r.OtLosses), Shutouts: int(r.Shutouts),
		}
	}
	sortLines(lines, func(l GoalieLine) (int64, Window) { return l.PlayerID, l.Window })
	return lines, nil
}
