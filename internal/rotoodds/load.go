package rotoodds

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
)

// Forecast sizes: the start values (and so every daily lineup) come from a
// forecast of ValuationDraws draws at ValuationSeed whatever the request's,
// so a lineup never changes with the request's seed or draws; the outcomes
// are played DrawChunk draws at a time, so the per-game lines held stay
// bounded over a whole season.
const (
	ValuationDraws = 500
	ValuationSeed  = 1
	DrawChunk      = 50
)

// goaliePosition is Yahoo's goalie position.
const goaliePosition = "G"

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

// windowStart is the first day still to play.
func (r Report) windowStart() time.Time {
	if r.Today.Before(r.SeasonStart) {
		return r.SeasonStart
	}
	return r.Today
}

// rosterPlayer is a rostered player's NHL match.
type rosterPlayer struct {
	nhlID int64
	name  string
}

// simulateRemaining loads every team's latest roster and games to the
// season's end, sets the daily lineups from the valuation forecast's start
// values and plays the forecast's draws chunk by chunk.
func (s Service) simulateRemaining(ctx context.Context, c planner.Constraints, req Request, report *Report, in Input) (Odds, error) {
	clubs, err := s.seasonClubs(ctx, req.Season)
	if err != nil {
		return Odds{}, err
	}
	weeks := make([]planner.TeamWeek, len(report.Teams))
	for t := range report.Teams {
		week, err := planner.LoadTeamWeek(ctx, s.Queries, s.schedules(), planner.TeamWeekRequest{
			Season: req.Season, LeagueID: req.LeagueID, TeamID: report.Teams[t].TeamID,
			From: report.windowStart(), To: report.SeasonEnd, Now: req.Now, ExtraClubs: clubs,
		})
		if err != nil {
			return Odds{}, err
		}
		weeks[t] = week
		report.Teams[t].RosterDate, report.Teams[t].Schedule = week.RosterDate, week.Schedule
	}
	players, err := s.loadPlayers(ctx, weeks)
	if err != nil {
		return Odds{}, err
	}
	report.Players = make(map[int]string, len(players))
	for id, p := range players {
		report.Players[id] = p.name
	}
	input, err := s.forecastInput(ctx, req, report, weeks)
	if err != nil {
		return Odds{}, err
	}
	cfg := forecast.DefaultConfig()
	cfg.Draws, cfg.Seed = ValuationDraws, ValuationSeed
	valuation, err := forecast.Simulate(cfg, input)
	if err != nil {
		return Odds{}, fmt.Errorf("forecast the start values: %w", err)
	}
	values, forecasts := matchupodds.StartValues(report.Rules.Categories, valuation.Players), forecastsByID(valuation.Players)
	value := func(yahooID int) float64 { return values.Of(players[yahooID].nhlID) }
	for t, week := range weeks {
		week.Input.Roster = onForecastClubs(week.Input.Roster, players, forecasts)
		in.Teams[t].Starts = startsOf(c, week, value, players, forecasts)
		report.SparseStarters = appendSparse(report.SparseStarters, in.Teams[t].Starts, forecasts)
	}
	return s.play(ctx, req, report, in, input)
}

// play runs the outcome forecast over the starters and simulates its draws
// chunk by chunk.
func (s Service) play(ctx context.Context, req Request, report *Report, in Input, input forecast.Input) (Odds, error) {
	sim, err := newSimulation(in)
	if err != nil {
		return Odds{}, err
	}
	cfg := forecast.DefaultConfig()
	cfg.Draws, cfg.Seed = req.Draws, req.Seed
	result, err := forecast.SimulateGamesInChunks(cfg, input, startedPlayers(in), DrawChunk, func(_ int, games forecast.GameDraws) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		return sim.addChunk(games)
	})
	if err != nil {
		return Odds{}, fmt.Errorf("forecast the rest of the season: %w", err)
	}
	report.Forecast = result.Coverage
	return sim.finish()
}

// seasonClubs lists the season's NHL clubs, whose games every team's
// window loads: a rostered player is seated on the club the forecast plays
// him for (onForecastClubs), which need not be his club today.
func (s Service) seasonClubs(ctx context.Context, season int) ([]int64, error) {
	teams, err := s.Queries.GetSeasonTeams(ctx, int32(draft.NHLSeasonID(season)))
	if err != nil {
		return nil, fmt.Errorf("load the season's NHL clubs: %w", err)
	}
	clubs := make([]int64, 0, len(teams))
	for _, team := range teams {
		clubs = append(clubs, team.TeamID)
	}
	slices.Sort(clubs)
	return slices.Compact(clubs), nil
}

// onForecastClubs seats each rostered player the forecast plays on the
// club it plays him for: his club in his latest game before the cutoff
// (else his projected club). The planner reads a player's club today,
// which for a past cutoff (a backtest) may be a club he joined later, whose
// games the forecast never plays him in.
func onForecastClubs(roster []planner.RosterPlayer, players map[int]rosterPlayer, forecasts map[int64]forecast.PlayerForecast) []planner.RosterPlayer {
	out := slices.Clone(roster)
	for i, p := range out {
		if f, ok := forecasts[players[p.YahooPlayerID].nhlID]; ok && f.TeamID != 0 {
			out[i].NHLTeamID = f.TeamID
		}
	}
	return out
}

func (s Service) loadPlayers(ctx context.Context, weeks []planner.TeamWeek) (map[int]rosterPlayer, error) {
	var ids []int64
	for _, week := range weeks {
		for _, p := range week.Input.Roster {
			ids = append(ids, int64(p.YahooPlayerID))
		}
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

// forecastInput is the forecast of the rest of the season: the season's
// games before today, and the playable games of every roster's clubs to
// the season's end.
func (s Service) forecastInput(ctx context.Context, req Request, report *Report, weeks []planner.TeamWeek) (forecast.Input, error) {
	season := draft.NHLSeasonID(req.Season)
	prior, err := s.Forecasts.LoadPrior(ctx, s.Projection, season)
	if err != nil {
		return forecast.Input{}, fmt.Errorf("preseason projection: %w", err)
	}
	data, err := s.Forecasts.LoadSeason(ctx, season)
	if err != nil {
		return forecast.Input{}, err
	}
	input := data.Input(prior, report.Today, report.windowStart(), report.SeasonEnd)
	seen := map[int64]bool{}
	input.Schedule = nil
	for _, week := range weeks {
		for _, g := range week.Input.Games {
			if !g.Playable || seen[g.ID] {
				continue
			}
			seen[g.ID] = true
			input.Schedule = append(input.Schedule, forecast.Game{ID: g.ID, Date: g.Day, HomeTeamID: g.HomeTeamID, AwayTeamID: g.AwayTeamID})
		}
	}
	return input, nil
}

func forecastsByID(players []forecast.PlayerForecast) map[int64]forecast.PlayerForecast {
	out := make(map[int64]forecast.PlayerForecast, len(players))
	for _, p := range players {
		out[p.PlayerID] = p
	}
	return out
}

// startsOf sets each day's lineup of a team's latest roster the way the
// planner does (planner.Constraints.DayStarts) and turns it into starts:
// each started player's NHL match, kind (the forecast's, else goalie when
// Yahoo lists him as one), slot and the playable game of his club that day.
func startsOf(c planner.Constraints, week planner.TeamWeek, value func(int) float64, players map[int]rosterPlayer,
	forecasts map[int64]forecast.PlayerForecast) []Start {
	in := week.Input
	roster := make(map[int]planner.RosterPlayer, len(in.Roster))
	for _, p := range in.Roster {
		roster[p.YahooPlayerID] = p
	}
	var starts []Start
	for day := in.From; !day.After(in.To); day = day.AddDate(0, 0, 1) {
		for _, started := range c.DayStarts(day, in.Now, in.Roster, in.Games, value) {
			p := roster[started.YahooPlayerID]
			start := Start{Date: day, YahooPlayerID: started.YahooPlayerID, NHLPlayerID: players[started.YahooPlayerID].nhlID,
				Kind: projection.PlayerKindSkater, Slot: started.Slot, GameID: gameOf(in.Games, day, p.NHLTeamID)}
			if f, ok := forecasts[start.NHLPlayerID]; ok {
				start.Kind = f.Kind
			} else if slices.Contains(p.EligiblePositions, goaliePosition) {
				start.Kind = projection.PlayerKindGoalie
			}
			starts = append(starts, start)
		}
	}
	return starts
}

func gameOf(games []planner.Game, day time.Time, team int64) int64 {
	for _, g := range games {
		if g.Playable && day.Equal(g.Day) && (g.HomeTeamID == team || g.AwayTeamID == team) {
			return g.ID
		}
	}
	return 0
}

// startedPlayers are the NHL IDs of every started player, whose per-game
// draws the simulation reads.
func startedPlayers(in Input) []int64 {
	var ids []int64
	for _, team := range in.Teams {
		for _, s := range team.Starts {
			if s.NHLPlayerID != 0 && !slices.Contains(ids, s.NHLPlayerID) {
				ids = append(ids, s.NHLPlayerID)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

func appendSparse(ids []int, starts []Start, forecasts map[int64]forecast.PlayerForecast) []int {
	for _, s := range starts {
		if f, ok := forecasts[s.NHLPlayerID]; ok && f.Sparse && !slices.Contains(ids, s.YahooPlayerID) {
			ids = append(ids, s.YahooPlayerID)
		}
	}
	return ids
}
