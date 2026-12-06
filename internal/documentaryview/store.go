package documentaryview

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const seasonYearMultiplier = 10000

var documentarySnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// PGStore loads documentary evidence from PostgreSQL.
type PGStore struct {
	pool *pgxpool.Pool
	q    *sqlcdb.Queries
}

func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

func (s *PGStore) Load(ctx context.Context, allowed League) (Story, error) {
	var story Story
	err := pgx.BeginTxFunc(ctx, s.pool, documentarySnapshot, func(tx pgx.Tx) error {
		var err error
		story, err = (&PGStore{q: sqlcdb.New(tx)}).load(ctx, allowed)
		return err
	})
	if err != nil {
		return Story{}, err
	}
	return story, nil
}

func (s *PGStore) load(ctx context.Context, allowed League) (Story, error) {
	league, err := s.q.GetYahooLeague(ctx, allowed.ID)
	if err != nil {
		return Story{}, fmt.Errorf("load documentary league %d: %w", allowed.ID, err)
	}
	if !league.StartDate.Valid || !league.EndDate.Valid || league.EndDate.Time.Before(league.StartDate.Time) {
		return Story{}, fmt.Errorf("league %d has no valid season date range", league.ID)
	}
	teams, err := s.loadTeams(ctx, league.ID, allowed.LinkedTeams)
	if err != nil {
		return Story{}, err
	}
	standings, err := s.q.GetYahooTeamSummariesByLeague(ctx, league.ID)
	if err != nil {
		return Story{}, fmt.Errorf("load documentary standings: %w", err)
	}
	timeline, err := s.loadTimeline(ctx, league, standings)
	if err != nil {
		return Story{}, err
	}
	points, pointsErr := s.loadTurningPoints(ctx, league, standings)
	if pointsErr != nil && !errors.Is(pointsErr, ErrUnsupportedRules) {
		return Story{}, pointsErr
	}
	names, err := s.loadPlayerNames(ctx, league.LeagueKey)
	if err != nil {
		return Story{}, err
	}
	return Build(BuildInput{League: allowed, Teams: teams, PlayerNames: names,
		Timeline: timeline, TurningPoints: points, TurningPointErr: pointsErr}), nil
}

func (s *PGStore) loadTeams(ctx context.Context, leagueID int32, linked []int32) ([]Team, error) {
	rows, err := s.q.GetYahooTeamsByLeague(ctx, leagueID)
	if err != nil {
		return nil, fmt.Errorf("load documentary teams of league %d: %w", leagueID, err)
	}
	result := make([]Team, len(rows))
	for i, row := range rows {
		result[i] = Team{ID: row.ID, Name: row.Name, Linked: slices.Contains(linked, row.ID)}
	}
	return result, nil
}

func (s *PGStore) loadPlayerNames(ctx context.Context, leagueKey string) (map[int32]string, error) {
	rows, err := s.q.ListYahooLeaguePlayersWithNHL(ctx, leagueKey)
	if err != nil {
		return nil, fmt.Errorf("load documentary player names: %w", err)
	}
	result := make(map[int32]string, len(rows))
	for _, row := range rows {
		result[row.PlayerID] = row.FullName
	}
	return result, nil
}

func (s *PGStore) loadTimeline(ctx context.Context, league sqlcdb.YahooLeague,
	standings []sqlcdb.YahooTeamSummary,
) (documentary.Timeline, error) {
	rosters, err := s.q.GetYahooTeamRostersByLeague(ctx, league.ID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load documentary rosters: %w", err)
	}
	transactions, err := s.q.GetYahooTransactionsByLeague(ctx, league.ID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load documentary transactions: %w", err)
	}
	games, err := s.q.GetGamesBySeason(ctx, fullSeasonID(league.Season))
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load documentary games: %w", err)
	}
	return documentary.Build(documentary.Input{
		League: documentary.League{ID: league.ID, Season: fullSeasonID(league.Season), NumTeams: league.NumTeams,
			Start: league.StartDate.Time, End: league.EndDate.Time},
		Standings: timelineStandings(standings), Rosters: timelineRosters(rosters),
		Transactions: timelineTransactions(transactions), Games: timelineGames(games),
	})
}

func fullSeasonID(startYear int32) int32 {
	if startYear >= seasonYearMultiplier {
		return startYear
	}
	return startYear*seasonYearMultiplier + startYear + 1
}
