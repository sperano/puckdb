package graph

import (
	"context"
	"errors"

	"github.com/sperano/puckdb/internal/replay"
	"github.com/sperano/puckdb/internal/winprob"
	"github.com/vektah/gqlparser/v2/gqlerror"
)

const ErrorCodeWinProbabilityNotPublished = "WIN_PROBABILITY_NOT_PUBLISHED"

var errGameStoryNotConfigured = errors.New("game story is not configured")

type GameStoryReader interface {
	Story(context.Context, int64) (winprob.Story, error)
}

func (r *Resolver) gameStory(ctx context.Context, gameID int64) (*winprob.Story, error) {
	if r.GameStory == nil {
		return nil, errGameStoryNotConfigured
	}
	story, err := r.GameStory.Story(ctx, gameID)
	if errors.Is(err, replay.ErrGameNotFound) {
		return nil, nil
	}
	if errors.Is(err, winprob.ErrNotPublished) {
		return nil, &gqlerror.Error{Message: err.Error(), Extensions: map[string]any{"code": ErrorCodeWinProbabilityNotPublished}}
	}
	if err != nil {
		return nil, err
	}
	return &story, nil
}
