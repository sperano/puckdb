package matchupodds

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// noSchedules is the schedule source of a Service without one.
type noSchedules struct{}

func (noSchedules) ClubSchedule(context.Context, int, string) (planner.ClubSchedule, error) {
	return planner.ClubSchedule{}, planner.ErrNoSchedule
}

func (s Service) schedules() planner.ScheduleSource {
	if s.Schedules == nil {
		return noSchedules{}
	}
	return s.Schedules
}

// rosterPlayer is a rostered player's NHL match.
type rosterPlayer struct {
	nhlID int64
	name  string
}

// remaining is what the rest of the week is played with: both teams'
// windows, the rostered (and extra) players' NHL matches, the forecast
// players' start values and forecasts.
type remaining struct {
	weeks     [2]planner.TeamWeek
	players   map[int]rosterPlayer
	values    ValueTable
	forecasts map[int64]forecast.PlayerForecast
}

// load assembles the simulation input: the teams' names and week-to-date
// totals and, when days are left, their rosters, the forecast and the
// lineups of the rest of the week. extra are players Teams[0] may add
// (matchup scenarios): the forecast keeps their draws too, and their clubs'
// games are loaded.
func (s Service) load(ctx context.Context, c planner.Constraints, req Request, report *Report, extra []planner.RosterPlayer) (Input, remaining, error) {
	in := Input{Rules: report.Rules, Draws: req.Draws}
	for t := range report.Teams {
		team, err := s.Queries.GetYahooTeam(ctx, sqlcdb.GetYahooTeamParams{LeagueID: int32(req.LeagueID), ID: int32(report.Teams[t].TeamID)})
		if err != nil {
			return Input{}, remaining{}, fmt.Errorf("load league %d team %d: %w", req.LeagueID, report.Teams[t].TeamID, err)
		}
		report.Teams[t].Name = team.Name
	}
	if err := s.loadCurrent(ctx, c, req, report); err != nil {
		return Input{}, remaining{}, err
	}
	var rem remaining
	if report.Remaining() {
		var err error
		if rem, err = s.loadRemaining(ctx, c, req, report, &in, extra); err != nil {
			return Input{}, remaining{}, err
		}
	}
	for t := range in.Teams {
		in.Teams[t].TeamID, in.Teams[t].Current = report.Teams[t].TeamID, report.Teams[t].Current
	}
	return in, rem, nil
}

// windowStart is the first day still to play.
func (r Report) windowStart() time.Time {
	if r.Today.Before(r.WeekStart) {
		return r.WeekStart
	}
	return r.Today
}

func (s Service) loadRemaining(ctx context.Context, c planner.Constraints, req Request, report *Report, in *Input,
	extra []planner.RosterPlayer) (remaining, error) {
	var rem remaining
	for t := range rem.weeks {
		week, err := planner.LoadTeamWeek(ctx, s.Queries, s.schedules(), planner.TeamWeekRequest{
			Season: req.Season, LeagueID: req.LeagueID, TeamID: report.Teams[t].TeamID,
			From: report.windowStart(), To: report.WeekEnd, Now: req.Now, ExtraClubs: extraClubs(t, extra),
		})
		if err != nil {
			return remaining{}, err
		}
		rem.weeks[t] = week
		report.Teams[t].RosterDate, report.Teams[t].Schedule = week.RosterDate, week.Schedule
	}
	var err error
	if rem.players, err = s.loadPlayers(ctx, rem.weeks, extra); err != nil {
		return remaining{}, err
	}
	report.Players = make(map[int]string, len(rem.players))
	for id, p := range rem.players {
		report.Players[id] = p.name
	}
	result, games, err := s.forecast(ctx, req, report, rem.weeks, rem.players)
	if err != nil {
		return remaining{}, err
	}
	in.Games = games.Players
	report.Forecast = result.Coverage
	rem.values = StartValues(report.Rules.Categories, result.Players)
	rem.forecasts = forecastsByID(result.Players)
	for t, week := range rem.weeks {
		lineups := dailyLineups(c, week.Input, rem.value(nil))
		report.Teams[t].Lineups = lineups
		in.Teams[t].Starts = startsOf(lineups, week.Input.Roster, week.Input.Games, rem.players, rem.forecasts)
		report.SparseStarters = appendSparse(report.SparseStarters, in.Teams[t].Starts, rem.forecasts)
	}
	return rem, nil
}

// value is a player's start value by Yahoo ID; override, when set, may
// replace it.
func (rem remaining) value(override func(yahooID int, value float64) float64) func(int) float64 {
	return func(yahooID int) float64 {
		v := rem.values.Of(rem.players[yahooID].nhlID)
		if override != nil {
			return override(yahooID, v)
		}
		return v
	}
}

// extraClubs are the clubs of the extra players, loaded for Teams[0] only.
func extraClubs(team int, extra []planner.RosterPlayer) []int64 {
	if team != 0 {
		return nil
	}
	var clubs []int64
	for _, p := range extra {
		if p.NHLTeamID != 0 && !slices.Contains(clubs, p.NHLTeamID) {
			clubs = append(clubs, p.NHLTeamID)
		}
	}
	slices.Sort(clubs)
	return clubs
}

func (s Service) loadPlayers(ctx context.Context, weeks [2]planner.TeamWeek, extra []planner.RosterPlayer) (map[int]rosterPlayer, error) {
	var ids []int64
	for _, week := range weeks {
		for _, p := range week.Input.Roster {
			ids = append(ids, int64(p.YahooPlayerID))
		}
	}
	for _, p := range extra {
		ids = append(ids, int64(p.YahooPlayerID))
	}
	rows, err := s.Queries.ListMatchupOddsPlayers(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("load rostered NHL players: %w", err)
	}
	players := make(map[int]rosterPlayer, len(rows))
	for _, row := range rows {
		players[int(row.YahooPlayerID)] = rosterPlayer{nhlID: row.NhlPlayerID, name: strings.TrimSpace(row.FirstName + " " + row.LastName)}
	}
	return players, nil
}

// Lineup valuation: the start values (and so every daily lineup) come from
// a forecast of these draws and seed whatever the request's, so a lineup
// never changes with the request's seed or draws; only the outcomes do,
// which the standard errors describe. A request with them reuses its own
// forecast.
const (
	ValuationDraws = 2000
	ValuationSeed  = 1
)

// forecast simulates the rest of the week's games of both rosters' clubs,
// keeping the rostered players' lines game by game, and returns the player
// summaries the start values read: the valuation forecast's
// (ValuationDraws, ValuationSeed).
func (s Service) forecast(ctx context.Context, req Request, report *Report,
	weeks [2]planner.TeamWeek, players map[int]rosterPlayer) (forecast.Result, forecast.GameDraws, error) {
	season := draft.NHLSeasonID(req.Season)
	prior, err := s.Forecasts.LoadPrior(ctx, s.Projection, season)
	if err != nil {
		return forecast.Result{}, forecast.GameDraws{}, fmt.Errorf("preseason projection: %w", err)
	}
	data, err := s.Forecasts.LoadSeason(ctx, season)
	if err != nil {
		return forecast.Result{}, forecast.GameDraws{}, err
	}
	input := data.Input(prior, report.Today, report.windowStart(), report.WeekEnd)
	input.Schedule = scheduleOf(weeks)
	keep := make([]int64, 0, len(players))
	for _, p := range players {
		keep = append(keep, p.nhlID)
	}
	slices.Sort(keep)
	cfg := forecast.DefaultConfig()
	cfg.Draws, cfg.Seed = req.Draws, req.Seed
	result, games, err := forecast.SimulateGames(cfg, input, keep)
	if err != nil {
		return forecast.Result{}, forecast.GameDraws{}, fmt.Errorf("forecast the rest of the week: %w", err)
	}
	if cfg.Draws == ValuationDraws && cfg.Seed == ValuationSeed {
		return result, games, nil
	}
	if err := ctx.Err(); err != nil {
		return forecast.Result{}, forecast.GameDraws{}, err
	}
	cfg.Draws, cfg.Seed = ValuationDraws, ValuationSeed
	valuation, err := forecast.Simulate(cfg, input)
	if err != nil {
		return forecast.Result{}, forecast.GameDraws{}, fmt.Errorf("forecast the start values: %w", err)
	}
	return valuation, games, nil
}

// scheduleOf merges both teams' playable games of the window.
func scheduleOf(weeks [2]planner.TeamWeek) []forecast.Game {
	seen := map[int64]bool{}
	var games []forecast.Game
	for _, week := range weeks {
		for _, g := range week.Input.Games {
			if !g.Playable || seen[g.ID] {
				continue
			}
			seen[g.ID] = true
			games = append(games, forecast.Game{ID: g.ID, Date: g.Day, HomeTeamID: g.HomeTeamID, AwayTeamID: g.AwayTeamID})
		}
	}
	return games
}

func forecastsByID(players []forecast.PlayerForecast) map[int64]forecast.PlayerForecast {
	out := make(map[int64]forecast.PlayerForecast, len(players))
	for _, p := range players {
		out[p.PlayerID] = p
	}
	return out
}

// dailyLineups sets each day's lineup of the roster as it stands the way
// the planner's optimizer does (planner.Constraints.DayLineup).
func dailyLineups(c planner.Constraints, in planner.StartsInput, value func(yahooID int) float64) []Lineup {
	var lineups []Lineup
	for day := in.From; !day.After(in.To); day = day.AddDate(0, 0, 1) {
		lineups = append(lineups, Lineup{Date: day, Started: c.DayLineup(day, in.Now, in.Roster, in.Games, value)})
	}
	return lineups
}

// startsOf turns the daily lineups of a team holding the rostered players
// into starts: each started player's NHL
// match, kind (the forecast's, else goalie when Yahoo lists him as one) and
// the playable game of his club that day.
func startsOf(lineups []Lineup, rostered []planner.RosterPlayer, games []planner.Game, players map[int]rosterPlayer,
	forecasts map[int64]forecast.PlayerForecast) []Start {
	roster := make(map[int]planner.RosterPlayer, len(rostered))
	for _, p := range rostered {
		roster[p.YahooPlayerID] = p
	}
	var starts []Start
	for _, day := range lineups {
		for _, id := range day.Started {
			p := roster[id]
			start := Start{Date: day.Date, YahooPlayerID: id, NHLPlayerID: players[id].nhlID, Kind: projection.PlayerKindSkater}
			if f, ok := forecasts[start.NHLPlayerID]; ok {
				start.Kind = f.Kind
			} else if slices.Contains(p.EligiblePositions, goaliePosition) {
				start.Kind = projection.PlayerKindGoalie
			}
			start.GameID = gameOf(games, day.Date, p.NHLTeamID)
			starts = append(starts, start)
		}
	}
	return starts
}

// goaliePosition is Yahoo's goalie position.
const goaliePosition = "G"

func gameOf(games []planner.Game, day time.Time, team int64) int64 {
	for _, g := range games {
		if g.Playable && day.Equal(g.Day) && (g.HomeTeamID == team || g.AwayTeamID == team) {
			return g.ID
		}
	}
	return 0
}

func appendSparse(ids []int, starts []Start, forecasts map[int64]forecast.PlayerForecast) []int {
	for _, s := range starts {
		if f, ok := forecasts[s.NHLPlayerID]; ok && f.Sparse && !slices.Contains(ids, s.YahooPlayerID) {
			ids = append(ids, s.YahooPlayerID)
		}
	}
	return ids
}
