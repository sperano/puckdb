package tradecompare

import (
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/trade"
)

// StaleGamesAfterDays is how many days before today the latest completed
// game may be before the forecast is said to miss recent games.
const StaleGamesAfterDays = 2

// Warning codes.
const (
	WarnRosterStale       = "roster_stale"
	WarnLeagueRosterStale = "league_rosters_stale"
	WarnNoLeagueRosters   = "no_league_rosters"
	WarnGamesStale        = "games_stale"
	WarnNoGames           = "no_games"
	WarnSchedulesMissing  = "schedules_missing"
	WarnUnforecastPlayers = "unforecast_players"
	WarnScenarioUnknown   = "scenario_unknown"
)

func (r *Report) warnings(today time.Time) []Warning {
	var out []Warning
	add := func(code, format string, args ...any) {
		out = append(out, Warning{Code: code, Message: fmt.Sprintf(format, args...)})
	}
	for i, date := range r.RosterDates {
		if date.Before(today) {
			add(WarnRosterStale, "team %d's latest imported roster is of %s, before today's fantasy day %s: moves since are not seen",
				r.Teams[i].TeamID, day(date), day(today))
		}
	}
	switch {
	case r.PoolRosterDate.IsZero():
		add(WarnNoLeagueRosters, "no league roster is imported by today: no replacement is offered")
	case r.PoolRosterDate.Before(today):
		add(WarnLeagueRosterStale, "the unrostered players are those of the league's rosters of %s, before today %s: some may have been added since",
			day(r.PoolRosterDate), day(today))
	}
	if len(r.Schedule.MissingClubs) > 0 {
		add(WarnSchedulesMissing, "NHL clubs %s have no cached schedule: only their imported games count", joinIDs(r.Schedule.MissingClubs))
	}
	if r.Scenario.Status == trade.StatusUnknown {
		add(WarnScenarioUnknown, "the scenario depends on rules or data the league does not state: read the caveats")
	}
	if r.Evaluation == nil {
		return out
	}
	switch {
	case r.LatestGame.IsZero():
		add(WarnNoGames, "no completed game of the season is imported: the forecast is the preseason projection alone")
	case r.LatestGame.Before(today.AddDate(0, 0, -StaleGamesAfterDays)):
		add(WarnGamesStale, "the latest imported game is of %s: the forecast misses the games since", day(r.LatestGame))
	}
	for _, team := range r.Evaluation.Teams {
		var ids []int
		for _, p := range team.Players {
			if !p.Forecast {
				ids = append(ids, p.YahooPlayerID)
			}
		}
		if len(ids) > 0 {
			add(WarnUnforecastPlayers, "team %d: no forecast for Yahoo players %s (no NHL match or no club): valued at nothing",
				team.TeamID, joinIDs(ids))
		}
	}
	return out
}

func day(t time.Time) string {
	return t.Format(time.DateOnly)
}

func joinIDs[T int | int64](ids []T) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = fmt.Sprint(id)
	}
	return strings.Join(parts, ", ")
}
