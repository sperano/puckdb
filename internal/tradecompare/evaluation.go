package tradecompare

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradeeval"
)

// evalInput is what every variant's evaluation reads: one forecast over the
// longest horizon, whose draws a shorter horizon reads the first days of.
type evalInput struct {
	result  forecast.Result
	draws   *sharedDraws
	nhlIDs  map[int]int64
	weights map[int]float64
	games   []planner.Game
	now     time.Time
}

// errDrawsPending stops an evaluation that only recorded the players it
// needs draws of.
var errDrawsPending = errors.New("forecast draws pending")

// sharedDraws serves every variant the per-game draws of one simulation:
// the same config and input give the same draws whatever players are kept,
// so the variants first record the players they need (recording), then one
// SimulateGames keeps them all. A later request for a player not recorded
// simulates again, correct but slower.
type sharedDraws struct {
	// ctx ends the comparison: no simulation starts once it is done.
	ctx       context.Context
	cfg       forecast.Config
	input     forecast.Input
	recording bool
	covered   map[int64]bool
	draws     forecast.GameDraws
	// simulations counts the SimulateGames runs.
	simulations int
}

func (d *sharedDraws) source(keep []int64) (forecast.GameDraws, error) {
	if d.recording {
		for _, id := range keep {
			d.covered[id] = true
		}
		return forecast.GameDraws{}, errDrawsPending
	}
	if slices.ContainsFunc(keep, func(id int64) bool { return !d.covered[id] }) {
		if err := d.ctx.Err(); err != nil {
			return forecast.GameDraws{}, err
		}
		d.simulations++
		_, draws, err := forecast.SimulateGames(d.cfg, d.input, keep)
		return draws, err
	}
	return d.draws, nil
}

// simulate ends the recording: one simulation keeps every recorded player.
func (d *sharedDraws) simulate() error {
	d.recording = false
	if err := d.ctx.Err(); err != nil {
		return err
	}
	d.simulations++
	_, draws, err := forecast.SimulateGames(d.cfg, d.input, slices.Sorted(maps.Keys(d.covered)))
	if err != nil {
		return fmt.Errorf("forecast draws: %w", err)
	}
	d.draws = draws
	return nil
}

// evaluationInput loads the league's pool, the season's preseason
// projection and games so far, forecasts the loaded horizon and weighs the
// categories, recording what it read in the report.
func (s Service) evaluationInput(ctx context.Context, loaded trade.Loaded, report *Report, today time.Time) (evalInput, error) {
	c := loaded.Constraints
	pool, err := s.Source.Pool(ctx, c.LeagueKey)
	if err != nil {
		return evalInput{}, err
	}
	e := evalInput{nhlIDs: map[int]int64{}, games: loaded.Input.Games, now: loaded.Input.Now}
	nhlToYahoo := map[int64]int{}
	report.Players = make(map[int]PoolPlayer, len(pool))
	for _, p := range pool {
		report.Players[p.YahooPlayerID] = p
		if p.NHLPlayerID != 0 {
			e.nhlIDs[p.YahooPlayerID] = p.NHLPlayerID
			nhlToYahoo[p.NHLPlayerID] = p.YahooPlayerID
		}
	}
	season := draft.NHLSeasonID(report.Season)
	prior, err := s.Source.Prior(ctx, season)
	if err != nil {
		return evalInput{}, err
	}
	if len(prior.Players) == 0 {
		return evalInput{}, fmt.Errorf("season %d: %w: the projection has no player", season, ErrNoProjection)
	}
	report.Projection = ProjectionInfo{AsOf: prior.AsOf, Players: len(prior.Players)}
	data, err := s.Source.Season(ctx, season)
	if err != nil {
		return evalInput{}, err
	}
	report.Cutoff, report.LatestGame = today, latestGame(data.Games, today)
	cfg := forecast.DefaultConfig()
	cfg.Draws = s.draws()
	input := data.Input(prior, today, today, loaded.Input.To)
	input.Schedule = scheduleOf(loaded.Input.Games, input)
	e.draws = &sharedDraws{ctx: ctx, cfg: cfg, input: input, recording: true, covered: map[int64]bool{}}
	if err := ctx.Err(); err != nil {
		return evalInput{}, err
	}
	if e.result, err = forecast.Simulate(cfg, input); err != nil {
		return evalInput{}, fmt.Errorf("forecast the horizon: %w", err)
	}
	report.Forecast = e.result.Coverage
	e.weights, report.WeightNotes, err = planner.PoolWeights(c, projectionsByYahooID(prior.Players, nhlToYahoo), prior.Config.SeasonGames())
	if err != nil {
		return evalInput{}, err
	}
	return e, nil
}

func (s Service) draws() int {
	if s.Draws > 0 {
		return s.Draws
	}
	return DefaultDraws
}

// tradeevalInput is the evaluation input of any variant.
func (e evalInput) tradeevalInput() tradeeval.Input {
	return tradeeval.Input{
		Now: e.now, Games: e.games, NHLPlayerIDs: e.nhlIDs, Forecast: e.result, Weights: e.weights, Draws: e.draws.source,
	}
}

// latestGame is the date of the latest completed game before today; zero
// when there is none.
func latestGame(games []forecast.Game, today time.Time) time.Time {
	var latest time.Time
	for _, g := range games {
		if g.Date.Before(today) && g.Date.After(latest) {
			latest = g.Date
		}
	}
	return latest
}

// scheduleOf turns the horizon's playable games into the forecast's
// schedule, on their fantasy day: a game already among the played games, or
// without two distinct clubs, is left out.
func scheduleOf(games []planner.Game, in forecast.Input) []forecast.Game {
	seen := make(map[int64]bool, len(in.Played)+len(games))
	for _, g := range in.Played {
		seen[g.ID] = true
	}
	var out []forecast.Game
	for _, g := range games {
		day := g.Day.UTC()
		switch {
		case !g.Playable || seen[g.ID], g.HomeTeamID == 0, g.AwayTeamID == 0, g.HomeTeamID == g.AwayTeamID,
			day.Before(in.From), day.After(in.Through):
			continue
		}
		seen[g.ID] = true
		out = append(out, forecast.Game{ID: g.ID, Date: day, HomeTeamID: g.HomeTeamID, AwayTeamID: g.AwayTeamID})
	}
	return out
}

// projectionsByYahooID keys the projections by the Yahoo ID of their NHL
// player in the league's pool; the others are left out.
func projectionsByYahooID(players []projection.PlayerProjection, nhlToYahoo map[int64]int) map[int]projection.PlayerProjection {
	out := make(map[int]projection.PlayerProjection, len(players))
	for _, player := range players {
		if player.PlayerID == nil {
			continue
		}
		if id, ok := nhlToYahoo[*player.PlayerID]; ok {
			out[id] = player
		}
	}
	return out
}

// horizonVariant is the requested trade's scenario over another horizon;
// err when it cannot be built.
type horizonVariant struct {
	days     int
	scenario trade.Scenario
	err      error
}

// horizonVariants builds the scenarios of the sensitivity horizons other
// than the requested one.
func horizonVariants(loaded trade.Loaded, requested int, today time.Time) []horizonVariant {
	var out []horizonVariant
	for _, days := range SensitivityHorizonDays {
		if days == requested {
			continue
		}
		scenario, err := buildScenario(loaded, days, today)
		out = append(out, horizonVariant{days: days, scenario: scenario, err: err})
	}
	return out
}

// evaluateAll evaluates the requested scenario and the sensitivity variants
// on the draws of one simulation: a first pass records the players each
// evaluation needs, then the draws are simulated once, then each is
// evaluated. The variant without replacements needs no player beyond the
// requested scenario's, so it is evaluated only when the requested
// evaluation chose a replacement.
func evaluateAll(c planner.Constraints, base trade.Scenario, horizons []horizonVariant, e evalInput) (tradeeval.Evaluation, []Variant, error) {
	in := e.tradeevalInput()
	if _, err := tradeeval.Evaluate(c, base, in); err != nil && !errors.Is(err, errDrawsPending) {
		return tradeeval.Evaluation{}, nil, err
	}
	for _, h := range horizons {
		if h.err == nil {
			_, _ = tradeeval.Evaluate(c, h.scenario, in) // its error, if any, is reported by the second pass
		}
	}
	if err := e.draws.simulate(); err != nil {
		return tradeeval.Evaluation{}, nil, err
	}
	evaluation, err := tradeeval.Evaluate(c, base, in)
	if err != nil {
		return tradeeval.Evaluation{}, nil, err
	}
	var variants []Variant
	if chosenReplacements(evaluation) {
		without := base
		for i := range without.Teams {
			without.Teams[i].AddsAllowed = 0
		}
		variants = append(variants, variantOf(c, without, evaluation.Horizon.Days, false, in))
	}
	for _, h := range horizons {
		if h.err != nil {
			variants = append(variants, Variant{HorizonDays: h.days, Replacements: true, Err: h.err.Error()})
			continue
		}
		variants = append(variants, variantOf(c, h.scenario, h.days, true, in))
	}
	return evaluation, variants, nil
}

func chosenReplacements(evaluation tradeeval.Evaluation) bool {
	for _, t := range evaluation.Teams {
		if len(t.Replacements) > 0 {
			return true
		}
	}
	return false
}

func variantOf(c planner.Constraints, s trade.Scenario, days int, replacements bool, in tradeeval.Input) Variant {
	v := Variant{HorizonDays: days, Replacements: replacements, Status: s.Status}
	evaluation, err := tradeeval.Evaluate(c, s, in)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	for i, t := range evaluation.Teams {
		v.Teams[i] = VariantTeam{Value: t.Value, Categories: t.Categories, Replacements: len(t.Replacements)}
	}
	return v
}
