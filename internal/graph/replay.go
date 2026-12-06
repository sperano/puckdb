package graph

import (
	"context"
	"errors"

	"github.com/sperano/puckdb/internal/replay"
)

// errReplayNotConfigured is returned by replayTimeline when the resolver has
// no replay store (no database).
var errReplayNotConfigured = errors.New("replay timeline is not configured")

// ReplayTimelineReader builds one game's replay timeline; replay.PGStore in
// production. It returns replay.ErrGameNotFound for an unknown game.
type ReplayTimelineReader interface {
	Timeline(ctx context.Context, gameID int64) (replay.Timeline, error)
}

// replayTimeline answers null for an unknown game, so the client can tell
// it from a failure (such as a game above the timeline's bounds).
func (r *Resolver) replayTimeline(ctx context.Context, gameID int64) (*replay.Timeline, error) {
	if r.Replay == nil {
		return nil, errReplayNotConfigured
	}
	timeline, err := r.Replay.Timeline(ctx, gameID)
	if errors.Is(err, replay.ErrGameNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &timeline, nil
}
