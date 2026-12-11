package matchupodds

import (
	"context"
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// loadCurrent sums each team's week-to-date totals: the final regular-season
// box scores of the players its imported daily rosters held in a starting
// slot, from the week's first day through the day before today (or the
// week's last day when it is over), and records what that misses: days
// without an imported roster or NHL day, unfinished games, and active
// players with no NHL match.
func (s Service) loadCurrent(ctx context.Context, c planner.Constraints, req Request, report *Report) error {
	through := report.Today.AddDate(0, 0, -1)
	if report.WeekEnd.Before(through) {
		through = report.WeekEnd
	}
	if through.Before(report.WeekStart) {
		return nil
	}
	report.CurrentThrough = through
	rows, err := s.Queries.ListYahooLeagueRosterDailyProduction(ctx, sqlcdb.ListYahooLeagueRosterDailyProductionParams{
		LeagueID: int32(req.LeagueID), FromDate: pgDate(report.WeekStart), ToDate: pgDate(through),
		MinimumShutoutToiSeconds: projection.DefaultGoalieShutoutMinTOI,
	})
	if err != nil {
		return fmt.Errorf("load week-to-date production of league %d: %w", req.LeagueID, err)
	}
	report.addCurrent(c, rows)
	return s.loadCurrentCoverage(ctx, req, report, through)
}

func (r *Report) addCurrent(c planner.Constraints, rows []sqlcdb.ListYahooLeagueRosterDailyProductionRow) {
	starting := make(map[string]bool, len(c.StartingSlots))
	for _, slot := range c.StartingSlots {
		starting[slot.Position] = true
	}
	var rostered [2]map[time.Time]bool
	for t := range rostered {
		rostered[t] = map[time.Time]bool{}
	}
	for _, row := range rows {
		t := r.teamIndex(int(row.TeamID))
		if t < 0 {
			continue
		}
		rostered[t][row.Date.Time] = true
		if !starting[row.SelectedPosition] {
			continue
		}
		if !row.NhlPlayerID.Valid {
			r.Teams[t].UnmatchedActive++
			continue
		}
		r.Teams[t].Current.Add(RowTotals(row))
	}
	for t := range r.Teams {
		for day := r.WeekStart; !day.After(r.CurrentThrough); day = day.AddDate(0, 0, 1) {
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

// RowTotals converts one rostered player's production of a day into team
// components.
func RowTotals(row sqlcdb.ListYahooLeagueRosterDailyProductionRow) Totals {
	var t Totals
	t[Goals], t[Assists], t[Points], t[PlusMinus] = row.Goals, row.Assists, row.Points, row.PlusMinus
	t[PenaltyMinutes], t[PowerPlayPoints], t[ShotsOnGoal] = row.PenaltyMinutes, row.PowerPlayPoints, row.ShotsOnGoal
	t[FaceoffsWon], t[FaceoffsLost], t[Hits], t[BlockedShots] = row.FaceoffsWon, row.FaceoffsLost, row.Hits, row.BlockedShots
	t[Wins], t[Shutouts], t[GoalsAgainst] = row.Wins, row.Shutouts, row.GoalsAgainst
	t[ShotsAgainst], t[Saves], t[GoalieTOISeconds], t[GoalieAppearances] = row.ShotsAgainst, row.Saves, row.GoalieTOISeconds, row.GoalieGames
	return t
}

// loadCurrentCoverage lists the week's days so far that the NHL day import
// never recorded and that hold no imported game (a day whose import is only
// partly recorded still has its games), and the games not yet final.
func (s Service) loadCurrentCoverage(ctx context.Context, req Request, report *Report, through time.Time) error {
	imported, err := s.Queries.ListNHLDayImportDates(ctx, sqlcdb.ListNHLDayImportDatesParams{
		Season: int32(draft.NHLSeasonID(req.Season)), FromDate: pgDate(report.WeekStart), ToDate: pgDate(through),
	})
	if err != nil {
		return fmt.Errorf("load imported NHL days: %w", err)
	}
	games, err := s.Queries.ListRegularSeasonGameStates(ctx, sqlcdb.ListRegularSeasonGameStatesParams{
		FromDate: pgDate(report.WeekStart), ToDate: pgDate(through),
	})
	if err != nil {
		return fmt.Errorf("load the week's games: %w", err)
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
	for day := report.WeekStart; !day.After(through); day = day.AddDate(0, 0, 1) {
		if !seen[day] {
			report.MissingDayImports = append(report.MissingDayImports, day)
		}
	}
	return nil
}
