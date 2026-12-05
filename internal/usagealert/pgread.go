package usagealert

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/usagechange"
)

func snapshotFromRow(r sqlcdb.UsageAlertSnapshot) (Snapshot, error) {
	snap := Snapshot{
		ID: r.ID.String(), CreatedAt: r.CreatedAt.Time, LastSeenAt: r.LastSeenAt.Time,
		Set: Set{
			Season: int(r.Season), Cutoff: r.Cutoff.Time, CalculationVersion: r.CalculationVersion,
			FeatureVersion: r.FeatureVersion, DetectionVersion: r.DetectionVersion,
			ContentHash: r.ContentHash, InputRevision: r.InputRevision,
			Coverage: Coverage{
				FinalGames: int(r.FinalGames), ShiftChartGames: int(r.ShiftChartGames),
				PlayByPlayGames: int(r.PlayByPlayGames), LogsImportedGames: int(r.LogsImportedGames),
				LogsMissingGames: int(r.LogsMissingGames), LogsUnverifiableGames: int(r.LogsUnverifiableGames),
				LatestGameDate: r.LatestGameDate.Time, Skaters: int(r.Skaters), Goalies: int(r.Goalies),
			},
		},
	}
	if err := decodeJSON("status_counts", r.StatusCounts, &snap.Coverage.Statuses); err != nil {
		return Snapshot{}, err
	}
	return snap, nil
}

// readRows reads the selected players and their alerts into set.
func readRows(ctx context.Context, q *sqlcdb.Queries, id pgtype.UUID, req ReadRequest, set *Set) error {
	var team pgtype.Int8
	var players []int64
	if req.TeamID != 0 {
		team = pgtype.Int8{Int64: req.TeamID, Valid: true}
	} else {
		players = req.PlayerIDs
	}
	playerRows, err := q.ListUsageAlertPlayers(ctx, sqlcdb.ListUsageAlertPlayersParams{
		SnapshotID: id, PlayerIds: players, TeamID: team,
	})
	if err != nil {
		return fmt.Errorf("list players: %w", err)
	}
	set.Players = make([]PlayerStatus, len(playerRows))
	for i, r := range playerRows {
		p := PlayerStatus{PlayerID: r.PlayerID, Role: usagechange.Role(r.Role), TeamID: r.TeamID}
		if err := decodeJSON("metric_statuses", r.MetricStatuses, &p.Metrics); err != nil {
			return err
		}
		set.Players[i] = p
	}
	alertRows, err := q.ListUsageAlerts(ctx, sqlcdb.ListUsageAlertsParams{SnapshotID: id, PlayerIds: players, TeamID: team})
	if err != nil {
		return fmt.Errorf("list alerts: %w", err)
	}
	set.Alerts = make([]Alert, len(alertRows))
	for i, r := range alertRows {
		if set.Alerts[i], err = alertFromRow(r); err != nil {
			return fmt.Errorf("alert of player %d %s: %w", r.PlayerID, r.Metric, err)
		}
	}
	return nil
}

func alertFromRow(r sqlcdb.ListUsageAlertsRow) (Alert, error) {
	var base, recent windowJSON
	var brk *breakJSON
	var evidence []evidenceJSON
	if err := decodeJSON("baseline", r.Baseline, &base); err != nil {
		return Alert{}, err
	}
	if err := decodeJSON("recent", r.Recent, &recent); err != nil {
		return Alert{}, err
	}
	if r.RegimeBreak != nil {
		if err := decodeJSON("regime_break", r.RegimeBreak, &brk); err != nil {
			return Alert{}, err
		}
	}
	if err := decodeJSON("evidence", r.Evidence, &evidence); err != nil {
		return Alert{}, err
	}
	a := Alert{
		Rank: int(r.Rank), ExpiresOn: r.ExpiresOn.Time,
		Comparison: usagechange.Comparison{
			PlayerID: r.PlayerID, Role: usagechange.Role(r.Role), TeamID: r.TeamID,
			Metric: usagechange.MetricName(r.Metric), Category: usagechange.Category(r.Category),
			Status: usagechange.StatusChange, Direction: usagechange.Direction(r.Direction),
			Delta: r.Delta, StdErr: r.StdErr, Z: r.Z, CILow: r.CiLow, CIHigh: r.CiHigh,
			SupportingGames: int(r.SupportingGames), GamesWithValue: int(r.GamesWithValue),
		},
	}
	var err error
	if a.Baseline, err = base.window(); err != nil {
		return Alert{}, err
	}
	if a.Recent, err = recent.window(); err != nil {
		return Alert{}, err
	}
	if a.Break, err = brk.regimeBreak(); err != nil {
		return Alert{}, err
	}
	if a.Evidence, err = evidenceGames(evidence); err != nil {
		return Alert{}, err
	}
	return a, nil
}
