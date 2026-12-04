package newsevent

import (
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestPGLoadActiveEventsKeepsOnlyNamedActiveEvents runs LoadActiveEvents on
// the ListNewsEventsNear boundary fixture: the infinite since bound and the
// article no event cites must leave only the named players' active events,
// however recently an inactive one was reported.
func TestPGLoadActiveEventsKeepsOnlyNamedActiveEvents(t *testing.T) {
	pool := openNewsEventPGTestDB(t)
	q := sqlcdb.New(pool)
	for _, ev := range pgNearFixture() {
		insertStoredEvent(t, q, pool, ev)
	}

	cases := []struct {
		name    string
		players []news.Identity
		want    []int64
	}{
		{name: "NHL and Yahoo IDs", players: []news.Identity{pgPlayerA, pgPlayerD, pgUnresolved}, want: []int64{pgEvActiveOld, pgEvYahooOnlyUnnamed}},
		{name: "no active event", players: []news.Identity{pgPlayerB}, want: []int64{}},
		{
			name: "several active events", players: []news.Identity{pgPlayerC},
			want: []int64{pgEvContradictedOnly, pgEvSupportedByOther, pgEvUnnamedActive},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events, err := LoadActiveEvents(context.Background(), q, tc.players)
			require.NoError(t, err)
			assert.Equal(t, tc.want, eventIDs(events))
			for _, ev := range events {
				assert.Equal(t, LifecycleActive, ev.Lifecycle)
			}
		})
	}
}
