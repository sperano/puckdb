package documentary

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildReportsMissingPartialAndRevisedCaptures(t *testing.T) {
	created := instant("2026-10-01T15:00:00Z")
	revised := instant("2026-10-02T15:00:00Z")
	timeline, err := Build(Input{
		League: League{ID: 7, Season: 20262027, NumTeams: 2, Start: date("2026-10-01"), End: date("2026-10-03")},
		Standings: []Capture{
			{Date: date("2026-10-01"), TeamID: 1, CreatedAt: created, UpdatedAt: created},
			{Date: date("2026-10-01"), TeamID: 2, CreatedAt: created, UpdatedAt: revised},
			{Date: date("2026-10-02"), TeamID: 1, CreatedAt: created, UpdatedAt: created},
		},
		Rosters: []Capture{
			{Date: date("2026-10-01"), TeamID: 1},
			{Date: date("2026-10-01"), TeamID: 2},
			{Date: date("2026-10-02"), TeamID: 1},
		},
	})
	require.NoError(t, err)

	assert.Equal(t, Coverage{
		ExpectedDates: 3, StandingsCapturedDates: 1, StandingsPartialDates: 1, StandingsMissingDates: 1,
		RosterCapturedDates: 1, RosterPartialDates: 1, RosterMissingDates: 1,
	}, timeline.Coverage)
	assert.Equal(t, Event{
		Date: "2026-10-01", Source: SourceRef{Kind: SourceStandings, Key: "league:7/date:2026-10-01"},
		State: StateCaptured, Revised: true, Rows: 2, Teams: 2,
	}, findEvent(t, timeline.Events, SourceStandings, "2026-10-01"))
	assert.Equal(t, StateCaptured, findEvent(t, timeline.Events, SourceRoster, "2026-10-01").State)
	assert.Equal(t, StatePartial, findEvent(t, timeline.Events, SourceStandings, "2026-10-02").State)
	assert.Equal(t, StateMissing, findEvent(t, timeline.Events, SourceRoster, "2026-10-03").State)
}

func TestBuildMarksTransactionOrderingAmbiguity(t *testing.T) {
	shared := instant("2026-10-02T02:30:00Z") // Oct 1 in Yahoo's Pacific fantasy day.
	timeline, err := Build(Input{
		League:  League{ID: 7, Season: 20262027, NumTeams: 1, Start: date("2026-10-01"), End: date("2026-10-02")},
		Rosters: []Capture{{Date: date("2026-10-01"), TeamID: 1}},
		Transactions: []Transaction{
			{Key: "7.l.7.tr.2", Type: "add", At: shared},
			{Key: "7.l.7.tr.1", Type: "drop", At: shared},
			{Key: "7.l.7.tr.3", Type: "trade"},
		},
	})
	require.NoError(t, err)

	assert.Equal(t, 3, timeline.Coverage.AmbiguousTransactions)
	assert.Equal(t, 1, timeline.Coverage.UndatedTransactions)
	transactions := eventsOfKind(timeline.Events, SourceTransaction)
	require.Len(t, transactions, 3)
	assert.Equal(t, "7.l.7.tr.1", transactions[0].Source.Key, "same-time rows use their source key only for stable output")
	assert.Equal(t, "2026-10-01", transactions[0].Date)
	assert.True(t, transactions[0].IntradayAmbiguous)
	assert.Equal(t, StateUndated, transactions[2].State)
	assert.Empty(t, transactions[2].Date)
}

func TestBuildFiltersDatedTransactionsToRangeAndRetainsUndatedEvidence(t *testing.T) {
	timeline, err := Build(Input{
		League: League{ID: 7, Season: 20262027, NumTeams: 1, Start: date("2026-10-02"), End: date("2026-10-02")},
		Transactions: []Transaction{
			{Key: "before", At: instant("2026-10-01T17:00:00Z")},
			{Key: "inside", At: instant("2026-10-02T17:00:00Z")},
			{Key: "after", At: instant("2026-10-03T17:00:00Z")},
			{Key: "undated"},
		},
	})
	require.NoError(t, err)

	transactions := eventsOfKind(timeline.Events, SourceTransaction)
	require.Len(t, transactions, 2)
	assert.Equal(t, "inside", transactions[0].Source.Key)
	assert.Equal(t, "undated", transactions[1].Source.Key)
	assert.Equal(t, 1, timeline.Coverage.UndatedTransactions)
	assert.Equal(t, 1, timeline.Coverage.AmbiguousTransactions)
}

func TestBuildReportsOnlyFinalNHLResults(t *testing.T) {
	timeline, err := Build(Input{
		League: League{ID: 7, Season: 20262027, NumTeams: 1, Start: date("2026-10-01"), End: date("2026-10-02")},
		Games: []Game{
			{ID: 2, Date: date("2026-10-02"), Start: instant("2026-10-02T23:00:00Z"), HomeScore: 3, AwayScore: 1},
			{ID: 1, Date: date("2026-10-01"), Start: instant("2026-10-01T23:00:00Z"), Final: true,
				HomeScore: 4, AwayScore: 2},
			{ID: 3, Date: date("2026-09-30"), Final: true},
		},
	})
	require.NoError(t, err)

	assert.Equal(t, 1, timeline.Coverage.NHLFinalGames)
	assert.Equal(t, 1, timeline.Coverage.NHLUnfinishedGames)
	games := eventsOfKind(timeline.Events, SourceNHLGame)
	require.Len(t, games, 2)
	assert.Equal(t, StateFinal, games[0].State)
	require.NotNil(t, games[0].HomeScore)
	assert.Equal(t, int32(4), *games[0].HomeScore)
	assert.Equal(t, StateUnfinished, games[1].State)
	assert.Nil(t, games[1].HomeScore, "an unfinished score is not presented as a result")
	assert.Nil(t, games[1].AwayScore, "an unfinished score is not presented as a result")
}

func TestBuildRejectsUnknownOrReversedSeasonRange(t *testing.T) {
	for _, league := range []League{
		{ID: 7, Start: date("2026-10-01")},
		{ID: 7, Start: date("2026-10-02"), End: date("2026-10-01")},
	} {
		_, err := Build(Input{League: league})
		require.EqualError(t, err, "league 7 has no valid season date range")
	}
}

func findEvent(t *testing.T, events []Event, kind, eventDate string) Event {
	t.Helper()
	for _, event := range events {
		if event.Source.Kind == kind && event.Date == eventDate {
			return event
		}
	}
	require.FailNow(t, "event not found", "%s on %s", kind, eventDate)
	return Event{}
}

func eventsOfKind(events []Event, kind string) []Event {
	var result []Event
	for _, event := range events {
		if event.Source.Kind == kind {
			result = append(result, event)
		}
	}
	return result
}

func date(value string) time.Time {
	parsed, err := time.Parse(time.DateOnly, value)
	if err != nil {
		panic(err)
	}
	return parsed
}

func instant(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		panic(err)
	}
	return parsed
}
