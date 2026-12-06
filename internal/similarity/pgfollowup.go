package similarity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

func (s *PGSource) Followups(ctx context.Context, neighbors []Neighbor, horizons []int, asOf time.Time) ([]Followup, error) {
	var result []Followup
	for _, neighbor := range neighbors {
		for _, horizon := range horizons {
			row, err := s.loadFollowup(ctx, neighbor, horizon, asOf)
			if err != nil {
				return nil, err
			}
			result = append(result, row)
		}
	}
	return result, nil
}

func (s *PGSource) loadFollowup(ctx context.Context, neighbor Neighbor, horizon int, asOf time.Time) (Followup, error) {
	row := Followup{PlayerID: neighbor.PlayerID, Season: neighbor.Season, Horizon: horizon}
	lastSeason := addSeasons(neighbor.Season, horizon)
	metadata, err := sqlcdb.New(s.pool).GetSeason(ctx, int32(lastSeason))
	if errors.Is(err, pgx.ErrNoRows) {
		row.Status = FollowupUnavailable
		return row, nil
	}
	if err != nil {
		return Followup{}, fmt.Errorf("similarity follow-up season %d: %w", lastSeason, err)
	}
	if !metadata.StandingsEnd.Valid || dateOnly(asOf).Before(dateOnly(metadata.StandingsEnd.Time)) {
		row.Status = FollowupCensored
		return row, nil
	}
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(games_played), 0)::int,
count(DISTINCT season) FILTER (WHERE games_played > 0)::int
FROM player_season_totals WHERE player_id = $1 AND league_abbrev = 'NHL'
AND game_type = 'regular_season' AND season > $2 AND season <= $3`,
		neighbor.PlayerID, int32(neighbor.Season), int32(lastSeason)).Scan(&row.Games, &row.Seasons)
	if err != nil {
		return Followup{}, fmt.Errorf("similarity follow-up: %w", err)
	}
	row.Status = FollowupObserved
	return row, nil
}

func addSeasons(season, count int) int {
	start := season / 10_000
	return (start+count)*10_000 + start + count + 1
}
