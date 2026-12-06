package planner

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/nhl-api-go/nhl"
)

// ScheduleCoverage says which roster and extra clubs' games came from a
// cached schedule.
type ScheduleCoverage struct {
	// MissingClubs lists the roster's and the extra NHL clubs (ascending IDs) with no
	// cached schedule or no season_teams row for the season: their games
	// come from imported days only, so a window past the last imported day
	// has none of them.
	MissingClubs []int64
	// FetchedAt is the oldest fetch time of the schedules read: a game
	// postponed or rescheduled since is not seen. Zero when none was read.
	FetchedAt time.Time
}

// importedGame is a games row of the window; Date is its NHL game date.
type importedGame struct {
	Game
	Date time.Time
}

// loadSchedules reads the clubs' schedules, keyed by game ID (a game between
// two roster clubs is in both schedules).
func loadSchedules(ctx context.Context, q Queries, schedules ScheduleSource, season int, teams []int64) (map[int64]ScheduledGame, ScheduleCoverage, error) {
	seasonTeams, err := q.GetSeasonTeams(ctx, int32(nhl.NewSeason(season).ID()))
	if err != nil {
		return nil, ScheduleCoverage{}, fmt.Errorf("load season %d teams: %w", season, err)
	}
	abbrevOf := make(map[int64]string, len(seasonTeams))
	for _, team := range seasonTeams {
		abbrevOf[team.TeamID] = team.Abbrev
	}
	games := map[int64]ScheduledGame{}
	var coverage ScheduleCoverage
	for _, team := range teams {
		abbrev, ok := abbrevOf[team]
		if !ok {
			coverage.MissingClubs = append(coverage.MissingClubs, team)
			continue
		}
		schedule, err := schedules.ClubSchedule(ctx, season, abbrev)
		if errors.Is(err, ErrNoSchedule) {
			coverage.MissingClubs = append(coverage.MissingClubs, team)
			continue
		}
		if err != nil {
			return nil, ScheduleCoverage{}, err
		}
		if coverage.FetchedAt.IsZero() || schedule.FetchedAt.Before(coverage.FetchedAt) {
			coverage.FetchedAt = schedule.FetchedAt
		}
		for _, game := range schedule.Games {
			games[game.ID] = game
		}
	}
	slices.Sort(coverage.MissingClubs)
	return games, coverage, nil
}

// mergeGames returns the window's games: every scheduled game whose NHL date
// falls in [from, to], and the imported games no schedule read lists (their
// clubs' schedules are missing). A schedule is refetched on every season
// fetch while a game is left to finish, so its date wins over an imported
// row's: a rescheduled game moves to its new date. An imported row that is
// not playable on the same date stays unplayable, since the cached schedule
// may lack the postponement (see cachedScheduleGame).
func mergeGames(c Constraints, from, to time.Time, imported []importedGame, scheduled map[int64]ScheduledGame) []Game {
	unplayable := map[int64]time.Time{}
	var games []Game
	for _, row := range imported {
		if _, ok := scheduled[row.ID]; !ok {
			games = append(games, row.Game)
		} else if !row.Playable {
			unplayable[row.ID] = row.Date
		}
	}
	from, to = truncateDay(from), truncateDay(to)
	for _, sg := range scheduled {
		if sg.Date.Before(from) || sg.Date.After(to) {
			continue
		}
		date, postponed := unplayable[sg.ID]
		game := Game{
			ID: sg.ID, HomeTeamID: sg.HomeTeamID, AwayTeamID: sg.AwayTeamID, Day: sg.Date,
			Playable: sg.Playable && !(postponed && date.Equal(sg.Date)),
		}
		if !sg.Start.IsZero() {
			game.Start = sg.Start
			game.Day = c.FantasyDay(sg.Start)
		}
		games = append(games, game)
	}
	slices.SortFunc(games, func(a, b Game) int {
		return cmp.Or(a.Day.Compare(b.Day), cmp.Compare(a.ID, b.ID))
	})
	return games
}
