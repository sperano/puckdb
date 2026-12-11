package rotoodds

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// loadCurrent rebuilds each team's season-to-date totals: the final
// regular-season box scores of the players its imported daily rosters held
// in a starting slot, from the season's first day through the day before
// today (or the season's last day once it is over), day by day under the
// games limits, and records what that misses: days without an imported
// roster or NHL day, unfinished games, and active players with no NHL
// match.
func (s Service) loadCurrent(ctx context.Context, req Request, report *Report) error {
	through := report.Today.AddDate(0, 0, -1)
	if report.SeasonEnd.Before(through) {
		through = report.SeasonEnd
	}
	if through.Before(report.SeasonStart) {
		return nil
	}
	report.CurrentThrough = through
	rows, err := s.Queries.ListYahooLeagueRosterDailyProduction(ctx, sqlcdb.ListYahooLeagueRosterDailyProductionParams{
		LeagueID: int32(req.LeagueID), FromDate: pgDate(report.SeasonStart), ToDate: pgDate(through),
		MinimumShutoutToiSeconds: projection.DefaultGoalieShutoutMinTOI,
	})
	if err != nil {
		return fmt.Errorf("load season-to-date production of league %d: %w", req.LeagueID, err)
	}
	report.addCurrent(rows)
	return s.loadCurrentCoverage(ctx, req, report, through)
}

// teamDay collects one team's starts of one day.
type teamDay struct {
	positions []int
	games     []int64
	totals    []matchupodds.Totals
}

// addCurrent adds the rows, ordered by date then team, day by day.
func (r *Report) addCurrent(rows []sqlcdb.ListYahooLeagueRosterDailyProductionRow) {
	limits := r.Rules.positionLimits()
	open := make([]bool, len(limits))
	used := make([][]int64, len(r.Teams))
	rostered := make([]map[time.Time]bool, len(r.Teams))
	for t := range r.Teams {
		used[t], rostered[t] = make([]int64, len(limits)), map[time.Time]bool{}
	}
	days := make([]teamDay, len(r.Teams))
	flush := func() {
		for t := range days {
			day := &days[t]
			r.Teams[t].LostGames += limitDay(limits, used[t], open, day.positions, day.games, func(i int) {
				r.Teams[t].Current.Add(day.totals[i])
			})
			*day = teamDay{}
		}
	}
	var date time.Time
	for _, row := range rows {
		if !row.Date.Time.Equal(date) {
			flush()
			date = row.Date.Time
		}
		t := r.teamIndex(int(row.TeamID))
		if t < 0 {
			continue
		}
		rostered[t][row.Date.Time] = true
		p, starting := r.Rules.position(row.SelectedPosition)
		if !starting {
			continue
		}
		if !row.NhlPlayerID.Valid {
			r.Teams[t].UnmatchedActive++
			continue
		}
		days[t].positions = append(days[t].positions, p)
		days[t].games = append(days[t].games, row.SkaterGames+row.GoalieGames)
		days[t].totals = append(days[t].totals, matchupodds.RowTotals(row))
	}
	flush()
	for t := range r.Teams {
		r.Teams[t].Used = r.Rules.usageOf(used[t])
		for day := r.SeasonStart; !day.After(r.CurrentThrough); day = day.AddDate(0, 0, 1) {
			if !rostered[t][day] {
				r.Teams[t].MissingRosterDays = append(r.Teams[t].MissingRosterDays, day)
			}
		}
	}
}

func (r *Report) teamIndex(teamID int) int {
	for t, team := range r.Teams {
		if team.TeamID == teamID {
			return t
		}
	}
	return -1
}

// loadCurrentCoverage lists the season's days so far that the NHL day
// import never recorded and that hold no imported game (a day whose import
// is only partly recorded still has its games), and the games not yet
// final.
func (s Service) loadCurrentCoverage(ctx context.Context, req Request, report *Report, through time.Time) error {
	imported, err := s.Queries.ListNHLDayImportDates(ctx, sqlcdb.ListNHLDayImportDatesParams{
		Season: int32(draft.NHLSeasonID(req.Season)), FromDate: pgDate(report.SeasonStart), ToDate: pgDate(through),
	})
	if err != nil {
		return fmt.Errorf("load imported NHL days: %w", err)
	}
	games, err := s.Queries.ListRegularSeasonGameStates(ctx, sqlcdb.ListRegularSeasonGameStatesParams{
		FromDate: pgDate(report.SeasonStart), ToDate: pgDate(through),
	})
	if err != nil {
		return fmt.Errorf("load the season's games: %w", err)
	}
	seen := make(map[time.Time]bool, len(imported)+len(games))
	for _, day := range imported {
		seen[day.Time] = true
	}
	for _, game := range games {
		seen[game.GameDate.Time] = true
		if !game.Final {
			report.UnfinishedGames = append(report.UnfinishedGames, game.ID)
		}
	}
	for day := report.SeasonStart; !day.After(through); day = day.AddDate(0, 0, 1) {
		if !seen[day] {
			report.MissingDayImports = append(report.MissingDayImports, day)
		}
	}
	return nil
}
