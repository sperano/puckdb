package projection

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ScheduleSource counts a club's scheduled regular-season games, for the
// target season's length of a season the games table holds only the
// imported days of (planner.CachedSchedules reads the cached club
// schedules).
type ScheduleSource interface {
	// ScheduledGames returns the club's scheduled regular-season games of
	// the season (start year), or false when the source has no schedule.
	ScheduledGames(ctx context.Context, startYear int, teamAbbrev string) (int, bool, error)
}

// loadSeasonLengths reads nhl-baseline-v8's season lengths: each history
// season's games per club on or before cutoff, and the target season's
// (seasonLength). Earlier models load none.
func (r *PGStore) loadSeasonLengths(ctx context.Context, cfg Config, targetSeason int, cutoff pgtype.Date) ([]SeasonLength, error) {
	if !followsSeasonLength(cfg.ModelVersion) {
		return nil, nil
	}
	rows, err := r.queries.ListProjectionSeasonLengths(ctx, sqlcdb.ListProjectionSeasonLengthsParams{
		MinSeason:    int32(historyFloorSeason(targetSeason, cfg.LookbackSeasons)),
		TargetSeason: int32(targetSeason),
		Cutoff:       cutoff,
	})
	if err != nil {
		return nil, fmt.Errorf("load history season lengths: %w", err)
	}
	lengths := make([]SeasonLength, 0, len(rows)+1)
	for _, row := range rows {
		lengths = append(lengths, SeasonLength{Season: int(row.Season), ClubGames: row.ClubGames})
	}
	target, known, err := r.seasonLength(ctx, targetSeason)
	if err != nil {
		return nil, err
	}
	if known {
		lengths = append(lengths, SeasonLength{Season: targetSeason, ClubGames: target})
	}
	return lengths, nil
}

// seasonLength is a season's games per club: from the games table once a
// later season exists (every game imported), else the average of its clubs'
// cached schedules (Schedules). It is unknown (false) for a season with
// neither, or a club without a schedule; Generate then keeps the config's
// MaxGames.
func (r *PGStore) seasonLength(ctx context.Context, season int) (float64, bool, error) {
	completed, err := r.queries.GetProjectionCompletedSeasonLength(ctx, int32(season))
	if err != nil {
		return 0, false, fmt.Errorf("load season %d length: %w", season, err)
	}
	if completed > 0 {
		return completed, true, nil
	}
	if r.Schedules == nil {
		return 0, false, nil
	}
	return r.scheduledSeasonLength(ctx, season)
}

func (r *PGStore) scheduledSeasonLength(ctx context.Context, season int) (float64, bool, error) {
	teams, err := r.queries.GetSeasonTeams(ctx, int32(season))
	if err != nil {
		return 0, false, fmt.Errorf("load season %d clubs: %w", season, err)
	}
	if len(teams) == 0 {
		return 0, false, nil
	}
	total := 0
	for _, team := range teams {
		games, ok, err := r.Schedules.ScheduledGames(ctx, seasonStartYear(season), team.Abbrev)
		if err != nil {
			return 0, false, fmt.Errorf("count season %d games of %s: %w", season, team.Abbrev, err)
		}
		if !ok || games <= 0 {
			return 0, false, nil
		}
		total += games
	}
	return float64(total) / float64(len(teams)), true, nil
}
