package graph

import (
	"context"
	"errors"
	"fmt"
	"math"

	"github.com/rs/zerolog/log"
	"github.com/vektah/gqlparser/v2/gqlerror"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/replayfantasy"
)

// ErrorCodeTeamNotLinked is the extensions.code of replayFantasyNight for a
// team that is not one of the caller's teams of the game's season.
const ErrorCodeTeamNotLinked = "TEAM_NOT_LINKED"

// ReplayFantasyReader serves the replay's fantasy-team night view, scoped by
// the caller's user ID (replayfantasy.Service in production).
type ReplayFantasyReader interface {
	Teams(ctx context.Context, userID string, gameID int64) ([]replayfantasy.Team, error)
	Night(ctx context.Context, userID string, gameID int64, leagueID, teamID int32) (replayfantasy.Night, error)
}

var (
	// errReplayFantasyNotConfigured is returned when the resolver has no
	// ReplayFantasy (no database).
	errReplayFantasyNotConfigured = errors.New("replay fantasy view is not configured")
	// errInvalidFantasyID rejects a league or team ID that is not a positive
	// 32-bit integer, before it could wrap into another team's ID.
	errInvalidFantasyID = errors.New("invalid fantasy team reference")
)

// scopedReplayFantasy returns the reader and the ID of the user behind the
// request; an anonymous request never reaches the reader.
func (r *Resolver) scopedReplayFantasy(ctx context.Context) (ReplayFantasyReader, string, error) {
	if r.ReplayFantasy == nil {
		return nil, "", errReplayFantasyNotConfigured
	}
	user, err := appuser.Current(ctx)
	if err != nil {
		return nil, "", err
	}
	return r.ReplayFantasy, user.ID, nil
}

func (r *Resolver) replayFantasyTeams(ctx context.Context, gameID int64) ([]*replayfantasy.Team, error) {
	reader, userID, err := r.scopedReplayFantasy(ctx)
	if err != nil {
		return nil, err
	}
	teams, err := reader.Teams(ctx, userID, gameID)
	if errors.Is(err, replayfantasy.ErrGameNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, clientReplayFantasyError("replayFantasyTeams", err)
	}
	out := make([]*replayfantasy.Team, len(teams))
	for i := range teams {
		out[i] = &teams[i]
	}
	return out, nil
}

func (r *Resolver) replayFantasyNight(ctx context.Context, gameID int64, leagueID, teamID int) (*replayfantasy.Night, error) {
	reader, userID, err := r.scopedReplayFantasy(ctx)
	if err != nil {
		return nil, err
	}
	league, err := fantasyID("leagueId", leagueID)
	if err != nil {
		return nil, err
	}
	team, err := fantasyID("teamId", teamID)
	if err != nil {
		return nil, err
	}
	night, err := reader.Night(ctx, userID, gameID, league, team)
	if errors.Is(err, replayfantasy.ErrGameNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, clientReplayFantasyError("replayFantasyNight", err)
	}
	return &night, nil
}

// fantasyID checks one league or team ID before narrowing it.
func fantasyID(field string, v int) (int32, error) {
	if v < 1 || v > math.MaxInt32 {
		return 0, fmt.Errorf("%w: %s %d is not a positive 32-bit integer", errInvalidFantasyID, field, v)
	}
	return int32(v), nil
}

// clientReplayFantasyError gives a team outside the caller's its error code,
// returns the request's own end as is, and otherwise logs err and returns
// errMauriceInternal, so driver or SQL text never reaches the client.
func clientReplayFantasyError(op string, err error) error {
	switch {
	case errors.Is(err, replayfantasy.ErrTeamNotLinked):
		return &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{"code": ErrorCodeTeamNotLinked}}
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return err
	}
	log.Error().Err(err).Str("operation", op).Msg("replay fantasy request failed")
	return errMauriceInternal
}
