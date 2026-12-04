package newsevent

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// ActiveEventQueries is what LoadActiveEvents reads: the query LoadNear
// reconciles a report against.
type ActiveEventQueries interface {
	ListNewsEventsNear(ctx context.Context, arg sqlcdb.ListNewsEventsNearParams) ([]sqlcdb.NewsEvent, error)
}

// noArticle is an article ID no article has (news_articles.id is a
// BIGSERIAL starting at 1), so ListNewsEventsNear adds no supported event.
const noArticle int64 = 0

// neverReported is a since bound no event's last report reaches, so
// ListNewsEventsNear keeps only the players' active events.
var neverReported = pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true}

// LoadActiveEvents reads the active events of many players in one query,
// in first-reported order, oldest first; an event stored under either of a
// player's IDs matches. It loads no evidence or history (LoadPlayerEvents
// does, for one player).
func LoadActiveEvents(ctx context.Context, q ActiveEventQueries, players []news.Identity) ([]StoredEvent, error) {
	params := sqlcdb.ListNewsEventsNearParams{
		NhlPlayerIds: []int64{}, YahooPlayerIds: []int32{}, Since: neverReported, ArticleID: noArticle,
	}
	for _, p := range players {
		if p.NHLPlayerID != 0 {
			params.NhlPlayerIds = append(params.NhlPlayerIds, p.NHLPlayerID)
		}
		if p.YahooPlayerID != 0 {
			params.YahooPlayerIds = append(params.YahooPlayerIds, int32(p.YahooPlayerID))
		}
	}
	if len(params.NhlPlayerIds) == 0 && len(params.YahooPlayerIds) == 0 {
		return nil, nil
	}
	rows, err := q.ListNewsEventsNear(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("list active news events of %d players: %w", len(players), err)
	}
	events := make([]StoredEvent, 0, len(rows))
	for _, row := range rows {
		if Lifecycle(row.Lifecycle) == LifecycleActive {
			events = append(events, eventFromRow(row))
		}
	}
	return events, nil
}
