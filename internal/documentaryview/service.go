package documentaryview

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/yahoolink"
)

var (
	ErrLeagueNotLinked  = errors.New("documentary league is not linked to the caller")
	ErrUnsupportedRules = errors.New("documentary turning points do not support the league rules")
)

// LinkLister lists the caller's teams within the instance allowlist.
type LinkLister interface {
	ListUserTeams(context.Context, pgtype.UUID, []int32) ([]yahoolink.Link, error)
}

// StoryLoader loads one league after Service has authorized it.
type StoryLoader interface {
	Load(context.Context, League) (Story, error)
}

// Service scopes documentaries to a caller's linked, allowlisted leagues.
type Service struct {
	links     LinkLister
	loader    StoryLoader
	leagueIDs []int32
}

func NewService(links LinkLister, loader StoryLoader, leagueIDs []int32) *Service {
	return &Service{links: links, loader: loader, leagueIDs: slices.Clone(leagueIDs)}
}

// Leagues lists one entry per league, with every linked team ID.
func (s *Service) Leagues(ctx context.Context, userID string) ([]League, error) {
	var id pgtype.UUID
	if err := id.Scan(userID); err != nil {
		return nil, fmt.Errorf("user id: %w", err)
	}
	links, err := s.links.ListUserTeams(ctx, id, s.leagueIDs)
	if err != nil {
		return nil, err
	}
	result := []League{}
	for _, link := range links {
		if len(result) == 0 || result[len(result)-1].ID != link.LeagueID {
			result = append(result, League{ID: link.LeagueID, Name: link.LeagueName, Season: link.Season})
		}
		league := &result[len(result)-1]
		if !slices.Contains(league.LinkedTeams, link.TeamID) {
			league.LinkedTeams = append(league.LinkedTeams, link.TeamID)
		}
	}
	return result, nil
}

// Story authorizes leagueID before the loader sees it.
func (s *Service) Story(ctx context.Context, userID string, leagueID int32) (Story, error) {
	leagues, err := s.Leagues(ctx, userID)
	if err != nil {
		return Story{}, err
	}
	for _, league := range leagues {
		if league.ID == leagueID {
			return s.loader.Load(ctx, league)
		}
	}
	return Story{}, ErrLeagueNotLinked
}
