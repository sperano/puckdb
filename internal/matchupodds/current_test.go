package matchupodds

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

func TestAddCurrentCountsOnlyMatchedStartingSlots(t *testing.T) {
	day := pgtype.Date{Time: testDay, Valid: true}
	row := func(slot string, nhlID int64, goals int64) sqlcdb.ListYahooLeagueRosterDailyProductionRow {
		return sqlcdb.ListYahooLeagueRosterDailyProductionRow{Date: day, TeamID: teamHome, SelectedPosition: slot,
			NhlPlayerID: pgtype.Int8{Int64: nhlID, Valid: nhlID != 0}, Goals: goals}
	}
	report := Report{WeekStart: testDay, CurrentThrough: testDay,
		Teams: [2]TeamReport{{TeamID: teamHome}, {TeamID: teamAway}}}

	report.addCurrent(planner.ConstraintsFor(testSnapshot("head")), []sqlcdb.ListYahooLeagueRosterDailyProductionRow{
		row("C", 8001, 2), row("BN", 8002, 5), row("C", 0, 3),
	})

	assert.Equal(t, int64(2), report.Teams[0].Current[Goals], "the bench player's goals are not counted")
	assert.Equal(t, 1, report.Teams[0].UnmatchedActive)
	assert.Empty(t, report.Teams[0].MissingRosterDays)
	assert.Equal(t, []time.Time{testDay}, report.Teams[1].MissingRosterDays)
}
