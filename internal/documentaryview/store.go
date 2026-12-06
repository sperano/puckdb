package documentaryview

import (
	"context"
	"errors"
	"fmt"

	"github.com/sperano/puckdb/internal/documentary"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const seasonYearMultiplier = 10000

// PGStore loads documentary evidence from PostgreSQL.
type PGStore struct{ q *sqlcdb.Queries }

func NewPGStore(db sqlcdb.DBTX) *PGStore { return &PGStore{q: sqlcdb.New(db)} }

func (s *PGStore) Load(ctx context.Context, allowed League) (Story, error) {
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
	timeline, err := s.loadTimeline(ctx, league)
	if err != nil {
		return Story{}, err
	}
	points, pointsErr := s.loadTurningPoints(ctx, league)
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
		result[i] = Team{ID: row.ID, Name: row.Name, Linked: containsID(linked, row.ID)}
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

func (s *PGStore) loadTimeline(ctx context.Context, league sqlcdb.YahooLeague) (documentary.Timeline, error) {
	standings, err := s.q.GetYahooTeamSummariesByLeague(ctx, league.ID)
	if err != nil {
		return documentary.Timeline{}, fmt.Errorf("load documentary standings: %w", err)
	}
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

func containsID(values []int32, target int32) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
