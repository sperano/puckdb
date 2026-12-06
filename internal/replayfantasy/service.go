package replayfantasy

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/sperano/puckdb/internal/yahoolink"
)

// LinkLister lists a user's linked Yahoo teams within a league allowlist
// (empty: every league); yahoolink.PGStore in production.
type LinkLister interface {
	ListUserTeams(ctx context.Context, userID pgtype.UUID, leagueIDs []int32) ([]yahoolink.Link, error)
}

// NightStore reads games and nights; PGStore in production.
type NightStore interface {
	Game(ctx context.Context, gameID int64) (Game, error)
	Night(ctx context.Context, gameID int64, team Team) (Night, error)
}

// Service serves the night view to the teams a user is linked to.
type Service struct {
	links     LinkLister
	store     NightStore
	leagueIDs []int32
}

// NewService returns a Service limited to leagueIDs (the instance's Yahoo
// league allowlist; empty means every league).
func NewService(links LinkLister, store NightStore, leagueIDs []int32) *Service {
	return &Service{links: links, store: store, leagueIDs: leagueIDs}
}

// Teams lists userID's teams of the game's season, ordered by league then
// team; ErrGameNotFound for an unknown game.
func (s *Service) Teams(ctx context.Context, userID string, gameID int64) ([]Team, error) {
	game, err := s.store.Game(ctx, gameID)
	if err != nil {
		return nil, err
	}
	return s.seasonTeams(ctx, userID, game)
}

// Night returns the night view of one of userID's teams: ErrGameNotFound for
// an unknown game, ErrTeamNotLinked for a team not among Teams.
func (s *Service) Night(ctx context.Context, userID string, gameID int64, leagueID, teamID int32) (Night, error) {
	game, err := s.store.Game(ctx, gameID)
	if err != nil {
		return Night{}, err
	}
	teams, err := s.seasonTeams(ctx, userID, game)
	if err != nil {
		return Night{}, err
	}
	for _, team := range teams {
		if team.LeagueID == leagueID && team.TeamID == teamID {
			return s.store.Night(ctx, gameID, team)
		}
	}
	return Night{}, ErrTeamNotLinked
}

func (s *Service) seasonTeams(ctx context.Context, userID string, game Game) ([]Team, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("user id: %w", err)
	}
	links, err := s.links.ListUserTeams(ctx, id, s.leagueIDs)
	if err != nil {
		return nil, err
	}
	teams := []Team{}
	for _, l := range links {
		if l.Season != game.StartYear() {
			continue
		}
		teams = append(teams, Team{LeagueID: l.LeagueID, LeagueName: l.LeagueName, TeamID: l.TeamID, TeamName: l.TeamName, Season: l.Season})
	}
	return teams, nil
}
