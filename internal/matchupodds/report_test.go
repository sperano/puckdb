package matchupodds

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

func TestReportWarnsAboutUnmatchedAndUnforecastStartsAndAnUnstatedMinimum(t *testing.T) {
	rules := testRules(t)
	rules.MinGoalieGames = planner.Limit{}
	report := Report{
		Rules: rules, Today: testDay, WeekEnd: testDay.AddDate(0, 0, 2),
		Teams:   [2]TeamReport{{TeamID: teamHome, RosterDate: testDay.AddDate(0, 0, -2)}, {TeamID: teamAway, RosterDate: testDay}},
		Players: map[int]string{11: "Known Player"},
	}
	unmatched := Start{Date: testDay, YahooPlayerID: 13, Kind: projection.PlayerKindSkater, GameID: 900}
	report.Odds.Coverage[0].UnforecastStarts = []Start{skaterStart(11, 900), unmatched, skaterStart(12, 900)}

	assert.Equal(t, []Warning{
		{Code: WarnGoalieMinimum, Message: "the league's goalie minimum is not stated: goalie categories are compared without one"},
		{Code: WarnRosterStale, Message: "team 3's latest imported roster is from 2026-12-07"},
		{Code: WarnUnmatchedStarts, Message: "team 3 has 1 start(s) of players with no NHL match, counted as nothing: Yahoo player 13 2026-12-09"},
		{Code: WarnUnforecastStarts, Message: "team 3 has 2 start(s) the forecast cannot play, counted as nothing: Known Player 2026-12-09, Yahoo player 12 2026-12-09"},
	}, report.warnings())
}

func TestDatesListsAtMostTheShownDays(t *testing.T) {
	var days []time.Time
	for d := range warnDatesShown + 2 {
		days = append(days, testDay.AddDate(0, 0, d))
	}
	assert.Equal(t, "2026-12-09, 2026-12-10, 2026-12-11, 2026-12-12, 2026-12-13, 2026-12-14, 2026-12-15 and 2 more", dates(days))
	assert.Equal(t, "2026-12-09", dates(days[:1]))
}
