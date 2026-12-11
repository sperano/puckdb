package graph

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
	"github.com/sperano/puckdb/internal/graph/generated"
	"github.com/sperano/puckdb/internal/replay"
	"github.com/sperano/puckdb/internal/winprob"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeGameStory struct {
	story winprob.Story
	err   error
}

func (f fakeGameStory) Story(context.Context, int64) (winprob.Story, error) { return f.story, f.err }

func TestGameStoryGraphQL(t *testing.T) {
	reader := fakeGameStory{story: winprob.Story{ModelVersion: winprob.ModelVersion, ModelHash: "hash",
		Points: []winprob.Point{}, TurningPoints: []winprob.TurningPoint{}}}
	schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{GameStory: reader}}))
	schema.AddTransport(transport.POST{})
	server := httptest.NewServer(schema)
	defer server.Close()
	response := postGraphQL(t, server, nil, `query { gameStory(gameId: 1) { modelVersion modelHash points { homeProbability } xg { available } } }`, nil)
	require.Empty(t, response.Errors)
	assert.JSONEq(t, `{"gameStory":{"modelVersion":"winprob-model-v1","modelHash":"hash","points":[],"xg":{"available":false}}}`, string(response.Data))
}

func TestGameStoryGraphQLErrors(t *testing.T) {
	for name, err := range map[string]error{"unknown": replay.ErrGameNotFound, "unpublished": winprob.ErrNotPublished} {
		t.Run(name, func(t *testing.T) {
			schema := handler.New(generated.NewExecutableSchema(generated.Config{Resolvers: &Resolver{GameStory: fakeGameStory{err: err}}}))
			schema.AddTransport(transport.POST{})
			server := httptest.NewServer(schema)
			defer server.Close()
			response := postGraphQL(t, server, nil, `query { gameStory(gameId: 1) { modelHash } }`, nil)
			assert.JSONEq(t, `{"gameStory":null}`, string(response.Data))
			if errors.Is(err, winprob.ErrNotPublished) {
				require.Len(t, response.Errors, 1)
				require.Equal(t, "WIN_PROBABILITY_NOT_PUBLISHED", response.Errors[0].Extensions["code"])
			} else {
				require.Empty(t, response.Errors)
			}
		})
	}
}
