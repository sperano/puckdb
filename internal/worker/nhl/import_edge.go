package nhl

import (
	"context"

	"github.com/jackc/pgx/v5/pgtype"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ImportEdgeTeamInput contains parameters for a single-team Edge import activity.
type ImportEdgeTeamInput struct {
	Season     int
	GameType   int
	TeamID     int64
	TeamAbbrev string
}

// EdgeStatsUpserter defines the interface for importing Edge stats to the database.
type EdgeStatsUpserter interface {
	// Skater (upsert via ON CONFLICT to handle parallel activities for traded players)
	UpsertEdgeSkaterStats(ctx context.Context, arg sqlcdb.UpsertEdgeSkaterStatsParams) error
	UpsertEdgeSkaterShotLocation(ctx context.Context, arg sqlcdb.UpsertEdgeSkaterShotLocationParams) error
	UpsertEdgeSkaterSogSummary(ctx context.Context, arg sqlcdb.UpsertEdgeSkaterSogSummaryParams) error

	// Goalie (upsert via ON CONFLICT to handle parallel activities for traded goalies)
	UpsertEdgeGoalieStats(ctx context.Context, arg sqlcdb.UpsertEdgeGoalieStatsParams) error
	UpsertEdgeGoalieShotLocationSummary(ctx context.Context, arg sqlcdb.UpsertEdgeGoalieShotLocationSummaryParams) error
	UpsertEdgeGoalieShotLocation(ctx context.Context, arg sqlcdb.UpsertEdgeGoalieShotLocationParams) error

	// Team (all upserts for consistency)
	UpsertEdgeTeamStats(ctx context.Context, arg sqlcdb.UpsertEdgeTeamStatsParams) error
	UpsertEdgeTeamSogSummary(ctx context.Context, arg sqlcdb.UpsertEdgeTeamSogSummaryParams) error
	UpsertEdgeTeamShotLocation(ctx context.Context, arg sqlcdb.UpsertEdgeTeamShotLocationParams) error
	UpsertEdgeTeamZoneTimeByStrength(ctx context.Context, arg sqlcdb.UpsertEdgeTeamZoneTimeByStrengthParams) error
	UpsertEdgeTeamShotDifferential(ctx context.Context, arg sqlcdb.UpsertEdgeTeamShotDifferentialParams) error
}

// ===== Per-team import activities (for fine-grained progress tracking) =====

// ImportEdgeTeam imports Edge team stats for a single team (detail + zone time).
func (a *SeasonsActivities) ImportEdgeTeam(ctx context.Context, input ImportEdgeTeamInput) error {
	scope, team := newEdgeImportScope(input.Season, input.GameType), input.team()
	if _, err := a.importEdgeTeamStats(ctx, scope, team); err != nil {
		return err
	}
	_, err := a.importEdgeTeamZoneTimeDetails(ctx, scope, team)
	return err
}

// ImportEdgeTeamSkaters imports Edge skater stats for a single team's roster.
func (a *SeasonsActivities) ImportEdgeTeamSkaters(ctx context.Context, input ImportEdgeTeamInput) error {
	_, err := a.importEdgeTeamSkaters(ctx, newEdgeImportScope(input.Season, input.GameType), input.team())
	return err
}

// ImportEdgeTeamGoalies imports Edge goalie stats for a single team's roster.
func (a *SeasonsActivities) ImportEdgeTeamGoalies(ctx context.Context, input ImportEdgeTeamInput) error {
	_, err := a.importEdgeTeamGoalies(ctx, newEdgeImportScope(input.Season, input.GameType), input.team())
	return err
}

// team returns the team the input addresses.
func (i ImportEdgeTeamInput) team() edgeTeam {
	return edgeTeam{id: nhlapi.TeamID(i.TeamID), abbrev: i.TeamAbbrev}
}

// pf32 creates a valid pgtype.Float4 from a float64.
func pf32(v float64) pgtype.Float4 {
	return pgtype.Float4{Float32: float32(v), Valid: true}
}

// pi32 creates a valid pgtype.Int4 from an int.
func pi32(v int) pgtype.Int4 {
	return pgtype.Int4{Int32: int32(v), Valid: true}
}
