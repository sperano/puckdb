package similarity

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

type observedFollowup struct {
	resultIndex int
	lastSeason  int
}

func (s *PGSource) Followups(ctx context.Context, neighbors []Neighbor, horizons []int, asOf time.Time) ([]Followup, error) {
	metadata, err := s.loadFollowupSeasons(ctx, neighbors, horizons)
	if err != nil {
		return nil, err
	}
	rows, observed := classifyFollowups(neighbors, horizons, metadata, asOf)
	if err := s.loadObservedFollowups(ctx, rows, observed); err != nil {
		return nil, err
	}
	return rows, nil
}

func (s *PGSource) loadFollowupSeasons(ctx context.Context, neighbors []Neighbor,
	horizons []int) (map[int]sqlcdb.Season, error) {
	seasons := make([]int, 0, len(neighbors)*len(horizons))
	for _, neighbor := range neighbors {
		for _, horizon := range horizons {
			seasons = append(seasons, addSeasons(neighbor.Season, horizon))
		}
	}
	slices.Sort(seasons)
	seasons = slices.Compact(seasons)
	result := make(map[int]sqlcdb.Season, len(seasons))
	queries := sqlcdb.New(s.pool)
	for _, season := range seasons {
		metadata, err := queries.GetSeason(ctx, int32(season))
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("similarity follow-up season %d: %w", season, err)
		}
		result[season] = metadata
	}
	return result, nil
}

func classifyFollowups(neighbors []Neighbor, horizons []int, metadata map[int]sqlcdb.Season,
	asOf time.Time) ([]Followup, []observedFollowup) {
	var rows []Followup
	var observed []observedFollowup
	for _, neighbor := range neighbors {
		for _, horizon := range horizons {
			row := Followup{PlayerID: neighbor.PlayerID, Season: neighbor.Season, Horizon: horizon}
			lastSeason := addSeasons(neighbor.Season, horizon)
			season, available := metadata[lastSeason]
			switch {
			case !available:
				row.Status = FollowupUnavailable
			case !season.StandingsEnd.Valid || dateOnly(asOf).Before(dateOnly(season.StandingsEnd.Time)):
				row.Status = FollowupCensored
			default:
				row.Status = FollowupObserved
				observed = append(observed, observedFollowup{resultIndex: len(rows), lastSeason: lastSeason})
			}
			rows = append(rows, row)
		}
	}
	return rows, observed
}

func (s *PGSource) loadObservedFollowups(ctx context.Context, result []Followup,
	observed []observedFollowup) error {
	if len(observed) == 0 {
		return nil
	}
	playerIDs := make([]int64, len(observed))
	seasons := make([]int32, len(observed))
	lastSeasons := make([]int32, len(observed))
	for i, request := range observed {
		row := result[request.resultIndex]
		playerIDs[i], seasons[i], lastSeasons[i] = row.PlayerID, int32(row.Season), int32(request.lastSeason)
	}
	rows, err := s.pool.Query(ctx, observedFollowupsSQL, playerIDs, seasons, lastSeasons)
	if err != nil {
		return fmt.Errorf("similarity follow-up: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ordinal int
		var games, seasonsPlayed int
		if err := rows.Scan(&ordinal, &games, &seasonsPlayed); err != nil {
			return fmt.Errorf("similarity follow-up: %w", err)
		}
		index := observed[ordinal-1].resultIndex
		result[index].Games, result[index].Seasons = games, seasonsPlayed
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("similarity follow-up: %w", err)
	}
	return nil
}

const observedFollowupsSQL = `WITH requested AS (
  SELECT player_id, season, last_season, ordinal
  FROM unnest($1::bigint[], $2::integer[], $3::integer[])
    WITH ORDINALITY AS r(player_id, season, last_season, ordinal)
)
SELECT r.ordinal, COALESCE(sum(t.games_played), 0)::int,
  count(DISTINCT t.season) FILTER (WHERE t.games_played > 0)::int
FROM requested r
LEFT JOIN player_season_totals t ON t.player_id = r.player_id
  AND t.league_abbrev = 'NHL' AND t.game_type = 'regular_season'
  AND t.season > r.season AND t.season <= r.last_season
GROUP BY r.ordinal ORDER BY r.ordinal`

func addSeasons(season, count int) int {
	start := season / 10_000
	return (start+count)*10_000 + start + count + 1
}
