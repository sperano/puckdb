package graph

import (
	"context"

	"github.com/sperano/puckdb/internal/documentaryview"
)

// DocumentaryReader serves league-scoped season stories for linked users.
type DocumentaryReader interface {
	Leagues(context.Context, string) ([]documentaryview.League, error)
	Story(context.Context, string, int32) (documentaryview.Story, error)
}
