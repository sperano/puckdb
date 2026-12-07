package tradeeval

import (
	"slices"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
)

// usageTracker collects the team's players and their lineup days.
type usageTracker struct {
	order []int
	byID  map[int]*PlayerUsage
}

func (u *usageTracker) of(e *evaluator, player planner.RosterPlayer, change trade.Change) *PlayerUsage {
	if p, ok := u.byID[player.YahooPlayerID]; ok {
		return p
	}
	p := &PlayerUsage{YahooPlayerID: player.YahooPlayerID, Change: change}
	p.NHLPlayerID = e.in.NHLPlayerIDs[player.YahooPlayerID]
	_, p.Forecast = e.forecastOf(player.YahooPlayerID)
	u.byID[player.YahooPlayerID] = p
	u.order = append(u.order, player.YahooPlayerID)
	return p
}

// evaluateTeam sums, in every draw, the lines of the players each day's
// lineup starts without and with the trade, and summarizes the outcomes.
func (e *evaluator) evaluateTeam(t *team, draws forecast.GameDraws) TeamEvaluation {
	usage := e.registerPlayers(t)
	before := e.accumulate(t, false, draws, usage)
	after := e.accumulate(t, true, draws, usage)
	out := TeamEvaluation{
		TeamID: t.scenario.TeamID, Replacements: t.added, ReplacementsConsidered: t.considered,
		Value: e.valueOutcome(before, after),
	}
	for _, s := range e.categories {
		out.Categories = append(out.Categories, categoryOutcome(s, before, after))
	}
	for _, id := range usage.order {
		out.Players = append(out.Players, *usage.byID[id])
	}
	return out
}

// registerPlayers lists the team's players in a stable order: the current
// roster, the received players, then the replacements added.
func (e *evaluator) registerPlayers(t *team) *usageTracker {
	u := &usageTracker{byID: map[int]*PlayerUsage{}}
	s := t.scenario
	for _, p := range s.Before {
		change := trade.ChangeKept
		switch {
		case slices.Contains(s.Sent, p.YahooPlayerID):
			change = trade.ChangeSent
		case slices.Contains(s.Dropped, p.YahooPlayerID):
			change = trade.ChangeDropped
		}
		u.of(e, p, change)
	}
	for _, p := range s.After {
		u.of(e, p, trade.ChangeReceived)
	}
	for _, r := range t.added {
		u.of(e, r.Player, ChangeAdded)
	}
	return u
}

// accumulate returns the lineups' totals in each draw over the horizon,
// recording each started player's days and expected games.
func (e *evaluator) accumulate(t *team, withTrade bool, draws forecast.GameDraws, usage *usageTracker) []totals {
	sums := make([]totals, draws.Draws)
	for _, day := range e.days {
		started, _ := e.lineup(day, e.rosterOn(t, withTrade, day, t.added))
		for _, player := range started {
			g := e.game(player, day)
			record := usage.of(e, player, trade.ChangeKept)
			if withTrade {
				record.StartsAfter++
				record.GamesAfter += g.playProb
			} else {
				record.StartsBefore++
				record.GamesBefore += g.playProb
			}
			e.addGame(sums, player, g.gameID, draws)
		}
	}
	return sums
}

// addGame adds a started player's draws of one game to the sums; nothing
// for a player or game the draws lack.
func (e *evaluator) addGame(sums []totals, player planner.RosterPlayer, gameID int64, draws forecast.GameDraws) {
	f, ok := e.forecastOf(player.YahooPlayerID)
	if !ok || gameID == 0 {
		return
	}
	lines, ok := draws.Players[f.PlayerID].Game(gameID)
	if !ok || len(lines) != len(sums) {
		return
	}
	for d := range sums {
		if f.Kind == projection.PlayerKindGoalie {
			sums[d].goalies.Add(lines[d])
		} else {
			sums[d].skaters.Add(lines[d])
		}
	}
}

// categoryOutcome summarizes one category over the draws where it is
// defined before and after the trade.
func categoryOutcome(s scoring, before, after []totals) CategoryOutcome {
	out := CategoryOutcome{Category: s.Category}
	var b, a, delta []float64
	better, worse := 0, 0
	for d := range before {
		bv, bok := before[d].category(s)
		av, aok := after[d].category(s)
		if !bok || !aok {
			out.Undefined++
			continue
		}
		b, a, delta = append(b, bv), append(a, av), append(delta, av-bv)
		switch signed := s.signed(av - bv); {
		case signed > 0:
			better++
		case signed < 0:
			worse++
		}
	}
	if n := len(delta); n > 0 {
		out.Defined = true
		out.Better, out.Worse = float64(better)/float64(n), float64(worse)/float64(n)
	}
	out.Before, out.After, out.Delta = forecast.Summarize(b), forecast.Summarize(a), forecast.Summarize(delta)
	return out
}

// valueOutcome summarizes the weighted value over the draws.
func (e *evaluator) valueOutcome(before, after []totals) ValueOutcome {
	b, a, delta := make([]float64, len(before)), make([]float64, len(before)), make([]float64, len(before))
	gains := 0
	for d := range before {
		b[d], a[d] = before[d].value(e.categories, e.refs), after[d].value(e.categories, e.refs)
		delta[d] = a[d] - b[d]
		if delta[d] > 0 {
			gains++
		}
	}
	out := ValueOutcome{Gain: float64(gains) / float64(max(len(before), 1))}
	out.Before, out.After, out.Delta = forecast.Summarize(b), forecast.Summarize(a), forecast.Summarize(delta)
	return out
}
