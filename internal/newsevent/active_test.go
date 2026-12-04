package newsevent

import (
	"context"
	"errors"
	"testing"

	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordingActiveQueries records the ListNewsEventsNear arguments and
// returns rows, or err.
type recordingActiveQueries struct {
	calls []sqlcdb.ListNewsEventsNearParams
	rows  []sqlcdb.NewsEvent
	err   error
}

func (q *recordingActiveQueries) ListNewsEventsNear(_ context.Context, arg sqlcdb.ListNewsEventsNearParams) ([]sqlcdb.NewsEvent, error) {
	q.calls = append(q.calls, arg)
	return q.rows, q.err
}

func TestLoadActiveEventsWithoutIDsSkipsTheQuery(t *testing.T) {
	q := &recordingActiveQueries{}
	events, err := LoadActiveEvents(context.Background(), q, []news.Identity{{Name: "No IDs"}})
	require.NoError(t, err)
	assert.Nil(t, events)
	assert.Empty(t, q.calls)
}

func TestLoadActiveEventsPassesIDsAndDropsInactiveRows(t *testing.T) {
	const nhlID int64 = 8478048
	const yahooID = 5698
	q := &recordingActiveQueries{rows: []sqlcdb.NewsEvent{
		{ID: 1, Lifecycle: string(LifecycleResolved), EventType: string(TypeInjury)},
		{ID: 2, Lifecycle: string(LifecycleActive), EventType: string(TypeSuspension)},
	}}
	events, err := LoadActiveEvents(context.Background(), q, []news.Identity{
		{NHLPlayerID: nhlID}, {YahooPlayerID: yahooID}, {NHLPlayerID: nhlID + 1, YahooPlayerID: yahooID + 1},
	})
	require.NoError(t, err)
	assert.Equal(t, []int64{2}, eventIDs(events))
	assert.Equal(t, TypeSuspension, events[0].Event.Type)
	require.Len(t, q.calls, 1)
	assert.Equal(t, sqlcdb.ListNewsEventsNearParams{
		NhlPlayerIds: []int64{nhlID, nhlID + 1}, YahooPlayerIds: []int32{yahooID, yahooID + 1},
		Since: neverReported, ArticleID: noArticle,
	}, q.calls[0])
}

func TestLoadActiveEventsWrapsQueryErrors(t *testing.T) {
	queryErr := errors.New("connection refused")
	_, err := LoadActiveEvents(context.Background(), &recordingActiveQueries{err: queryErr}, []news.Identity{{NHLPlayerID: 1}})
	require.ErrorIs(t, err, queryErr)
	assert.EqualError(t, err, "list active news events of 1 players: connection refused")
}
