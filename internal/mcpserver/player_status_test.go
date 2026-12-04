package mcpserver

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/news"
	"github.com/sperano/puckdb/internal/newsevent"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeStatusData is what fakeYahooQueries serves for the status columns:
// the league pool and the active news events, each with its calls.
type fakeStatusData struct {
	pool       []sqlcdb.ListYahooLeaguePlayersWithNHLRow
	poolErr    error
	poolKeys   []string
	events     []sqlcdb.NewsEvent
	eventsErr  error
	eventCalls []sqlcdb.ListNewsEventsNearParams
}

func (f *fakeYahooQueries) ListYahooLeaguePlayersWithNHL(_ context.Context, leagueKey string) ([]sqlcdb.ListYahooLeaguePlayersWithNHLRow, error) {
	f.status.poolKeys = append(f.status.poolKeys, leagueKey)
	return f.status.pool, f.status.poolErr
}

func (f *fakeYahooQueries) ListNewsEventsNear(_ context.Context, arg sqlcdb.ListNewsEventsNearParams) ([]sqlcdb.NewsEvent, error) {
	f.status.eventCalls = append(f.status.eventCalls, arg)
	return f.status.events, f.status.eventsErr
}

// Players of the status fixture: injured is in the pool with Yahoo's
// IR-LT and has an active injury event, healthy is in the pool with no
// status, and unlisted is in neither.
const (
	statusInjuredNHLID   int64 = 8478048
	statusInjuredYahooID int32 = 5698
	statusHealthyNHLID   int64 = 8478402
	statusHealthyYahooID int32 = 6743
	statusUnlistedNHLID  int64 = 8484000
	statusUnlistedYahoo  int32 = 9100
	// statusNoYahooNHLID has no Yahoo ID and no event of its own.
	statusNoYahooNHLID int64 = 8484001
)

var (
	statusFetchedAt  = time.Date(2026, time.December, 3, 14, 0, 0, 0, time.UTC)
	statusEffective  = time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)
	statusFirstNews  = time.Date(2026, time.November, 21, 15, 0, 0, 0, time.UTC)
	statusLatestNews = time.Date(2026, time.November, 24, 18, 0, 0, 0, time.UTC)
	statusLastNews   = time.Date(2026, time.November, 27, 9, 0, 0, 0, time.UTC)
)

// statusPoolRow is a pool row with Yahoo's status and note.
func statusPoolRow(yahooID int32, status, note string) sqlcdb.ListYahooLeaguePlayersWithNHLRow {
	return sqlcdb.ListYahooLeaguePlayersWithNHLRow{
		LeagueKey: allowedLeagueKey, PlayerID: yahooID, Status: status, InjuryNote: note,
		FetchedAt: pgtype.Timestamptz{Time: statusFetchedAt, Valid: true},
	}
}

// statusEvent is an active news event stored under nhlID and yahooID
// (0: none), first and last reported at first.
func statusEvent(id, nhlID int64, yahooID int32, typ newsevent.Type, first time.Time) sqlcdb.NewsEvent {
	return sqlcdb.NewsEvent{
		ID: id, NhlPlayerID: pgtype.Int8{Int64: nhlID, Valid: nhlID != 0}, YahooPlayerID: pgtype.Int4{Int32: yahooID, Valid: yahooID != 0},
		EventType: string(typ), ReportStatus: string(newsevent.StatusConfirmed), Lifecycle: string(newsevent.LifecycleActive),
		DurationKind: string(newsevent.DurationUnknown), FirstReportedAt: pgtype.Timestamptz{Time: first, Valid: true},
		LastReportedAt: pgtype.Timestamptz{Time: first, Valid: true},
	}
}

// statusFixture is the standard status data: the injured player's
// season-long injury (first reported last, under the Yahoo ID only, and
// reported again later) supersedes
// an older injury event in recency, and a trade event is no absence.
func statusFixture() fakeStatusData {
	older := statusEvent(1, statusInjuredNHLID, 0, newsevent.TypeInjury, statusFirstNews)
	older.DurationKind, older.DurationGames = string(newsevent.DurationGames), pgtype.Int4{Int32: 2, Valid: true}
	latest := statusEvent(2, 0, statusInjuredYahooID, newsevent.TypeInjury, statusLatestNews)
	latest.DurationKind = string(newsevent.DurationSeason)
	latest.EffectiveFrom = pgtype.Date{Time: statusEffective, Valid: true}
	latest.LastReportedAt = pgtype.Timestamptz{Time: statusLastNews, Valid: true}
	trade := statusEvent(3, statusHealthyNHLID, statusHealthyYahooID, newsevent.TypeTrade, statusLatestNews)
	return fakeStatusData{
		pool: []sqlcdb.ListYahooLeaguePlayersWithNHLRow{
			statusPoolRow(statusInjuredYahooID, "IR-LT", "Knee"),
			statusPoolRow(statusHealthyYahooID, "", ""),
		},
		events: []sqlcdb.NewsEvent{older, latest, trade},
	}
}

// injuredStatus, healthyStatus and unknownStatus are the columns the
// fixture's three players get.
var (
	injuredStatus = playerStatus{
		YahooStatus: "IR-LT", YahooInjuryNote: "Knee", YahooStatusAsOf: "2026-12-03",
		NewsAbsence: "injury", NewsReportStatus: "confirmed", NewsDuration: "season",
		NewsEffectiveFrom: "2026-11-20", NewsLastReported: "2026-11-27",
	}
	healthyStatus = playerStatus{
		YahooStatus: statusNone, YahooInjuryNote: statusNone, YahooStatusAsOf: "2026-12-03",
		NewsAbsence: statusUnknown, NewsReportStatus: statusUnknown, NewsDuration: statusUnknown,
		NewsEffectiveFrom: statusUnknown, NewsLastReported: statusUnknown,
	}
	unknownStatus = playerStatus{
		YahooStatus: statusUnknown, YahooInjuryNote: statusUnknown, YahooStatusAsOf: statusUnknown,
		NewsAbsence: statusUnknown, NewsReportStatus: statusUnknown, NewsDuration: statusUnknown,
		NewsEffectiveFrom: statusUnknown, NewsLastReported: statusUnknown,
	}
)

// statusHeader is the CSV header of the status columns.
var statusHeader = []string{"yahoo_status", "yahoo_injury_note", "yahoo_status_as_of", "news_absence",
	"news_report_status", "news_duration", "news_effective_from", "news_last_reported"}

// statusCells is s as CSV cells, in statusHeader order.
func statusCells(s playerStatus) []string {
	return []string{s.YahooStatus, s.YahooInjuryNote, s.YahooStatusAsOf, s.NewsAbsence,
		s.NewsReportStatus, s.NewsDuration, s.NewsEffectiveFrom, s.NewsLastReported}
}

func TestPlayerStatusesTellInjuredHealthyAndUnknownApart(t *testing.T) {
	q := newFakeYahooQueries()
	q.status = statusFixture()
	players := []news.Identity{
		{NHLPlayerID: statusInjuredNHLID, YahooPlayerID: int(statusInjuredYahooID)},
		{NHLPlayerID: statusHealthyNHLID, YahooPlayerID: int(statusHealthyYahooID)},
		{NHLPlayerID: statusUnlistedNHLID, YahooPlayerID: int(statusUnlistedYahoo)},
		{NHLPlayerID: statusNoYahooNHLID},
	}
	statuses, err := loadPlayerStatuses(context.Background(), q, allowedLeagueKey, players)
	require.NoError(t, err)

	assert.Equal(t, injuredStatus, statuses.statusOf(players[0]), "news_last_reported is the last report, not the first")
	assert.Equal(t, healthyStatus, statuses.statusOf(players[1]), "a trade is no absence")
	assert.Equal(t, unknownStatus, statuses.statusOf(players[2]))
	assert.Equal(t, unknownStatus, statuses.statusOf(players[3]), "a zero Yahoo ID matches no NHL-only event")
	assert.Equal(t, []string{allowedLeagueKey}, q.status.poolKeys)
	assert.Equal(t, []sqlcdb.ListNewsEventsNearParams{{
		NhlPlayerIds:   []int64{statusInjuredNHLID, statusHealthyNHLID, statusUnlistedNHLID, statusNoYahooNHLID},
		YahooPlayerIds: []int32{statusInjuredYahooID, statusHealthyYahooID, statusUnlistedYahoo},
		Since:          pgtype.Timestamptz{InfinityModifier: pgtype.Infinity, Valid: true},
	}}, q.status.eventCalls)
}

func TestPlayerStatusesMatchEventsByEitherID(t *testing.T) {
	q := newFakeYahooQueries()
	q.status = statusFixture()
	byNHL := news.Identity{NHLPlayerID: statusInjuredNHLID}
	byYahoo := news.Identity{YahooPlayerID: int(statusInjuredYahooID)}
	statuses, err := loadPlayerStatuses(context.Background(), q, allowedLeagueKey, []news.Identity{byNHL, byYahoo})
	require.NoError(t, err)

	nhlOnly := statuses.statusOf(byNHL)
	assert.Equal(t, statusUnknown, nhlOnly.YahooStatus, "no Yahoo ID: no pool row")
	assert.Equal(t, "games:2", nhlOnly.NewsDuration, "only the older event names the NHL ID")
	assert.Equal(t, statusUnknown, nhlOnly.NewsEffectiveFrom, "an event with no effective date")
	assert.Equal(t, injuredStatus, statuses.statusOf(byYahoo))
}

func TestSuspensionIsAnAbsence(t *testing.T) {
	q := newFakeYahooQueries()
	q.status.events = []sqlcdb.NewsEvent{statusEvent(1, statusHealthyNHLID, 0, newsevent.TypeSuspension, statusFirstNews)}
	player := news.Identity{NHLPlayerID: statusHealthyNHLID}
	statuses, err := loadPlayerStatuses(context.Background(), q, allowedLeagueKey, []news.Identity{player})
	require.NoError(t, err)
	assert.Equal(t, "suspension", statuses.statusOf(player).NewsAbsence)
}

func TestPlayerStatusesReportQueryErrors(t *testing.T) {
	player := []news.Identity{{NHLPlayerID: statusInjuredNHLID}}

	q := newFakeYahooQueries()
	q.status.poolErr = errors.New("pool down")
	_, err := loadPlayerStatuses(context.Background(), q, allowedLeagueKey, player)
	assert.EqualError(t, err, "load player pool of league "+allowedLeagueKey+": pool down")

	q = newFakeYahooQueries()
	q.status.eventsErr = errors.New("news down")
	_, err = loadPlayerStatuses(context.Background(), q, allowedLeagueKey, player)
	assert.EqualError(t, err, "list active news events of 1 players: news down")
}

func TestWithStatusesOfNoRowsReadsNothing(t *testing.T) {
	q := newFakeYahooQueries()
	rows, err := withStatuses(context.Background(), q, allowedLeagueKey, []int{},
		func(int) news.Identity { return news.Identity{} }, func(int, playerStatus) int { return 0 })
	require.NoError(t, err)
	assert.Empty(t, rows)
	assert.Empty(t, q.status.poolKeys)
	assert.Empty(t, q.status.eventCalls)
}
