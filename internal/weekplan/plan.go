package weekplan

import (
	"github.com/sperano/puckdb/internal/planner"
)

// plan fills the report from the loaded inputs: the week's counts, the
// baseline and the ranked plans, and the players they name.
func (r *Report) plan(in inputs, req Request) error {
	c := in.week.Constraints
	r.RosterDate, r.SeasonAdds, r.WeekAdds = in.week.RosterDate, in.week.SeasonAdds, in.week.WeekAdds
	r.Budget, r.Schedule = in.week.Budget, in.week.Schedule
	r.RankingSnapshot, r.Projection = in.read.Snapshot.ID, in.read.Snapshot.Projection
	r.MaxAdds, r.CarryGames = req.MaxAdds, req.CarryGames
	weights, notes, err := planner.PoolWeights(c, in.projections, in.seasonGames)
	if err != nil {
		return err
	}
	r.WeightNotes = notes
	widest, plans, err := rank(planned{
		constraints: c, maxAdds: req.MaxAdds,
		input: planner.OptimizeInput{
			Starts: in.week.Input, Budget: in.week.Budget, Candidates: in.candidates,
			Projections: in.projections, SeasonGames: in.seasonGames, Weights: weights, CarryGames: req.CarryGames,
		},
	})
	if err != nil {
		return err
	}
	r.Baseline, r.Plans = widest.Baseline, plans
	r.References, r.Unprojected = widest.References, widest.Unprojected
	r.Assumptions = append(append(append([]string{}, c.Assumptions...), widest.Assumptions...), waiverAssumption)
	r.Players = in.players(r)
	return nil
}

// players names every roster player and every player a plan adds.
func (in inputs) players(r *Report) map[int]Player {
	out := make(map[int]Player)
	add := func(p planner.RosterPlayer, onRoster bool) {
		player := Player{
			Name: p.Name, Team: in.clubAbbrevs[p.NHLTeamID], EligiblePositions: p.EligiblePositions,
			Availability: p.Availability, OnRoster: onRoster,
		}
		if row, ok := in.pool[p.YahooPlayerID]; ok && player.Name == "" {
			player.Name = row.FullName
		}
		if projected, ok := in.projections[p.YahooPlayerID]; ok {
			player.Projected, player.Uncertainty = true, projected.Uncertainty
		}
		out[p.YahooPlayerID] = player
	}
	for _, p := range in.week.Input.Roster {
		add(p, true)
	}
	for _, plan := range r.Plans {
		for _, move := range plan.Moves {
			for _, candidate := range in.candidates {
				if candidate.Player.YahooPlayerID == move.AddYahooPlayerID {
					add(candidate.Player, false)
				}
			}
		}
	}
	for _, id := range r.Unprojected {
		if p, ok := out[id]; ok {
			p.Projected = false
			out[id] = p
		}
	}
	return out
}
