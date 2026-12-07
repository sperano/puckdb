package forecast

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// SeasonData is a season's completed regular-season games and box-score
// lines, from which Input and HoldoutCase cut a cutoff's view.
type SeasonData struct {
	Season  int
	Games   []Game
	Skaters []SkaterGame
	Goalies []GoalieGame
}

// PGStore loads forecast inputs from PostgreSQL, read-only.
type PGStore struct {
	queries     *sqlcdb.Queries
	projections *projection.PGStore
}

// NewPGStore returns a PGStore on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore {
	return &PGStore{queries: sqlcdb.New(pool), projections: projection.NewPGStore(pool)}
}

// LoadPrior generates the preseason projection of season with cfg, as of
// the season's first day: the history before the season, never its games.
// It is generated, not stored.
func (s *PGStore) LoadPrior(ctx context.Context, cfg projection.Config, season int) (projection.Snapshot, error) {
	row, err := s.queries.GetSeason(ctx, int32(season))
	if err != nil {
		return projection.Snapshot{}, fmt.Errorf("load season %d: %w", season, err)
	}
	input, err := s.projections.LoadInput(ctx, cfg, season, row.StandingsStart.Time)
	if err != nil {
		return projection.Snapshot{}, err
	}
	return projection.Generate(cfg, input)
}

// LoadSeason reads a season's completed regular-season games and every
// skater and goalie line of them.
func (s *PGStore) LoadSeason(ctx context.Context, season int) (SeasonData, error) {
	data := SeasonData{Season: season}
	games, err := s.queries.ListForecastGames(ctx, int32(season))
	if err != nil {
		return SeasonData{}, fmt.Errorf("load season games: %w", err)
	}
	for _, g := range games {
		data.Games = append(data.Games, Game{ID: g.ID, Date: g.GameDate.Time, HomeTeamID: g.HomeTeamID, AwayTeamID: g.AwayTeamID})
	}
	skaters, err := s.queries.ListForecastSkaterGames(ctx, int32(season))
	if err != nil {
		return SeasonData{}, fmt.Errorf("load skater games: %w", err)
	}
	for _, r := range skaters {
		data.Skaters = append(data.Skaters, skaterGameFromRow(r))
	}
	goalies, err := s.queries.ListForecastGoalieGames(ctx, int32(season))
	if err != nil {
		return SeasonData{}, fmt.Errorf("load goalie games: %w", err)
	}
	for _, r := range goalies {
		data.Goalies = append(data.Goalies, GoalieGame{
			PlayerID: r.PlayerID, GameID: r.GameID, TeamID: r.TeamID, Date: r.GameDate.Time,
			Started: r.Started, Won: r.Won, TOISeconds: int(r.TOISeconds),
			ShotsAgainst: int(r.ShotsAgainst), Saves: int(r.Saves), GoalsAgainst: int(r.GoalsAgainst),
		})
	}
	return data, nil
}

func skaterGameFromRow(r sqlcdb.ListForecastSkaterGamesRow) SkaterGame {
	return SkaterGame{
		PlayerID: r.PlayerID, GameID: r.GameID, TeamID: r.TeamID, Date: r.GameDate.Time,
		Position: r.Position, TOISeconds: int(r.TOISeconds), Goals: int(r.Goals),
		Assists: int(r.Assists), PlusMinus: int(r.PlusMinus), PenaltyMinutes: int(r.PenaltyMinutes),
		PowerPlayPoints: int(r.PowerPlayPoints), ShotsOnGoal: int(r.ShotsOnGoal), Hits: int(r.Hits),
		BlockedShots: int(r.BlockedShots), FaceoffsWon: int(r.FaceoffsWon), FaceoffsLost: int(r.FaceoffsLost),
	}
}
