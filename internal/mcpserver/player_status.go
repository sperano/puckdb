package mcpserver

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/newsevent"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	// statusUnknown is a status column with no data behind it: the player
	// is not in the league's imported Yahoo pool, or has no active injury
	// or suspension event on record, or (news_effective_from) that event
	// has no effective date. It never means healthy.
	statusUnknown = "unknown"
	// statusNone is a Yahoo column of a player the league's pool lists
	// with no status or injury note: Yahoo reports nothing wrong.
	statusNone = "none"
)

// playerStatusDescription explains the columns of playerStatus in the
// descriptions of the tools that print them.
const playerStatusDescription = "Each row ends with the player's availability: yahoo_status (Yahoo's status code: " +
	"DTD, O, IR, IR-LT, NA, SUSP, ...) and yahoo_injury_note from the league's imported Yahoo player pool, as of " +
	"yahoo_status_as_of (the pool's fetch date), with none when Yahoo lists no status or note; news_absence (injury " +
	"or suspension), news_report_status (confirmed, reported or rumor), news_duration (games:N, days:N, " +
	"until_date:YYYY-MM-DD, season, indefinite, day_to_day, ... or unknown), news_effective_from and " +
	"news_last_reported describe the player's latest active injury or suspension news event (get_player_news " +
	"has its quotes). unknown means no data: the player is not in the pool, or has no such news event on record, " +
	"or (news_effective_from only) the event gives no effective date; it never means healthy."

// absenceEventTypes are the news event types that keep a player out.
var absenceEventTypes = map[newsevent.Type]bool{newsevent.TypeInjury: true, newsevent.TypeSuspension: true}

// playerStatus is a player's Yahoo status and latest active absence news
// event, as columns embedded at the end of a tool's rows.
type playerStatus struct {
	YahooStatus       string `json:"yahoo_status"`
	YahooInjuryNote   string `json:"yahoo_injury_note"`
	YahooStatusAsOf   string `json:"yahoo_status_as_of"`
	NewsAbsence       string `json:"news_absence"`
	NewsReportStatus  string `json:"news_report_status"`
	NewsDuration      string `json:"news_duration"`
	NewsEffectiveFrom string `json:"news_effective_from"`
	NewsLastReported  string `json:"news_last_reported"`
}

// playerStatusQueries is what loadPlayerStatuses reads.
type playerStatusQueries interface {
	ListYahooLeaguePlayersWithNHL(ctx context.Context, leagueKey string) ([]sqlcdb.ListYahooLeaguePlayersWithNHLRow, error)
	newsevent.ActiveEventQueries
}

// playerStatuses holds what statusOf needs for one league's players.
type playerStatuses struct {
	pool   map[int32]sqlcdb.ListYahooLeaguePlayersWithNHLRow
	events []newsevent.StoredEvent
}

// loadPlayerStatuses reads the league's Yahoo pool and the players' active
// news events, one query each.
func loadPlayerStatuses(ctx context.Context, q playerStatusQueries, leagueKey string, players []news.Identity) (playerStatuses, error) {
	pool, err := q.ListYahooLeaguePlayersWithNHL(ctx, leagueKey)
	if err != nil {
		return playerStatuses{}, fmt.Errorf("load player pool of league %s: %w", leagueKey, err)
	}
	events, err := newsevent.LoadActiveEvents(ctx, q, players)
	if err != nil {
		return playerStatuses{}, err
	}
	s := playerStatuses{pool: make(map[int32]sqlcdb.ListYahooLeaguePlayersWithNHLRow, len(pool))}
	for _, row := range pool {
		s.pool[row.PlayerID] = row
	}
	for _, ev := range events {
		if absenceEventTypes[ev.Event.Type] {
			s.events = append(s.events, ev)
		}
	}
	return s, nil
}

// statusOf builds the columns of one player.
func (s playerStatuses) statusOf(p news.Identity) playerStatus {
	status := playerStatus{
		YahooStatus: statusUnknown, YahooInjuryNote: statusUnknown, YahooStatusAsOf: statusUnknown,
		NewsAbsence: statusUnknown, NewsReportStatus: statusUnknown, NewsDuration: statusUnknown,
		NewsEffectiveFrom: statusUnknown, NewsLastReported: statusUnknown,
	}
	if row, ok := s.pool[int32(p.YahooPlayerID)]; ok && p.YahooPlayerID != 0 {
		status.YahooStatus = valueOrNone(row.Status)
		status.YahooInjuryNote = valueOrNone(row.InjuryNote)
		status.YahooStatusAsOf = row.FetchedAt.Time.UTC().Format(time.DateOnly)
	}
	if ev, ok := s.latestEvent(p); ok {
		status.NewsAbsence = string(ev.Event.Type)
		status.NewsReportStatus = string(ev.Event.Status)
		status.NewsDuration = durationCell(ev.Event.Duration)
		if !ev.Event.EffectiveOn.IsZero() {
			status.NewsEffectiveFrom = ev.Event.EffectiveOn.Format(time.DateOnly)
		}
		status.NewsLastReported = ev.LastReportedAt.UTC().Format(time.DateOnly)
	}
	return status
}

// latestEvent is the player's last-first-reported absence event: events
// are in first-reported order.
func (s playerStatuses) latestEvent(p news.Identity) (newsevent.StoredEvent, bool) {
	for i := len(s.events) - 1; i >= 0; i-- {
		ev := s.events[i].Event.Player
		if (p.NHLPlayerID != 0 && ev.NHLPlayerID == p.NHLPlayerID) ||
			(p.YahooPlayerID != 0 && ev.YahooPlayerID == p.YahooPlayerID) {
			return s.events[i], true
		}
	}
	return newsevent.StoredEvent{}, false
}

func valueOrNone(s string) string {
	if s == "" {
		return statusNone
	}
	return s
}

// withStatuses loads the statuses of the rows' players in the league and
// pairs each row with its player's columns.
func withStatuses[R, T any](ctx context.Context, q playerStatusQueries, leagueKey string, rows []R,
	identity func(R) news.Identity, combine func(R, playerStatus) T) ([]T, error) {
	if len(rows) == 0 {
		return []T{}, nil
	}
	players := make([]news.Identity, len(rows))
	for i, row := range rows {
		players[i] = identity(row)
	}
	statuses, err := loadPlayerStatuses(ctx, q, leagueKey, players)
	if err != nil {
		return nil, err
	}
	out := make([]T, len(rows))
	for i, row := range rows {
		out[i] = combine(row, statuses.statusOf(players[i]))
	}
	return out, nil
}
