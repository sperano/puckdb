package planner

import (
	"cmp"
	"fmt"
	"slices"
)

// addCandidates keeps the usable candidates, the MaxSearchCandidates best
// by optimistic gain, and explains every other one.
func (s *search) addCandidates(candidates []Candidate) error {
	onRoster := make(map[int]bool, len(s.players))
	for _, player := range s.players {
		onRoster[player.YahooPlayerID] = true
	}
	var kept []Candidate
	for _, candidate := range candidates {
		id := candidate.Player.YahooPlayerID
		if reason := s.candidateProblem(candidate, onRoster); reason != "" {
			s.skip(candidate, reason)
			continue
		}
		onRoster[id] = true
		kept = append(kept, candidate)
	}
	ranked := s.rankCandidates(kept)
	// Only the searched candidates join the universe; the rest are skipped.
	if searched := min(len(ranked), MaxSearchCandidates); len(s.players)+searched > maxUniversePlayers {
		return fmt.Errorf("%w: %d roster players and %d searched candidates, over %d", ErrInvalidPlanInput, len(s.players), searched, maxUniversePlayers)
	}
	for i, candidate := range ranked {
		if i >= MaxSearchCandidates {
			s.skip(candidate, fmt.Sprintf("not among the %d candidates of highest optimistic value", MaxSearchCandidates))
			continue
		}
		player := candidate.Player
		player.Slot = benchSlot
		s.addPlayer(player, s.availIndex(candidate))
		s.candidates = append(s.candidates, len(s.players)-1)
	}
	return nil
}

const benchSlot = "BN"

func (s *search) candidateProblem(candidate Candidate, seen map[int]bool) string {
	projection, projected := s.in.Projections[candidate.Player.YahooPlayerID]
	switch {
	case seen[candidate.Player.YahooPlayerID]:
		return "already on the roster or listed twice"
	case candidate.AvailableFrom.IsZero():
		return "no availability date"
	case s.availIndex(candidate) >= len(s.days):
		return "not available before the window ends"
	case !draftPlayers([]RosterPlayer{candidate.Player})[0].Resolved():
		return "no Yahoo base position"
	case !projected:
		return "no projection"
	}
	if _, err := lineFor(s.stats, projection, s.in.SeasonGames); err != nil {
		return "unusable projection: " + err.Error()
	}
	return ""
}

// rankCandidates orders candidates by decreasing optimistic gain over the
// whole window and the carry games, then Yahoo ID.
func (s *search) rankCandidates(candidates []Candidate) []Candidate {
	gain := make(map[int]float64, len(candidates))
	for _, candidate := range candidates {
		line, _ := lineFor(s.stats, s.in.Projections[candidate.Player.YahooPlayerID], s.in.SeasonGames)
		value := lineValue(s.stats, s.in.Weights, line, s.refs)
		gain[candidate.Player.YahooPlayerID] = s.optimisticGains(candidate.Player, value, s.availIndex(candidate))[0] +
			s.in.CarryGames*max(value, 0)
	}
	ranked := slices.Clone(candidates)
	slices.SortStableFunc(ranked, func(a, b Candidate) int {
		if order := cmp.Compare(gain[b.Player.YahooPlayerID], gain[a.Player.YahooPlayerID]); order != 0 {
			return order
		}
		return cmp.Compare(a.Player.YahooPlayerID, b.Player.YahooPlayerID)
	})
	return ranked
}

// availIndex is the first window day the candidate can start; len(days)
// when none.
func (s *search) availIndex(candidate Candidate) int {
	from := truncateDay(candidate.AvailableFrom)
	for d, day := range s.days {
		if !day.Before(from) {
			return d
		}
	}
	return len(s.days)
}

func (s *search) skip(candidate Candidate, reason string) {
	s.skipped = append(s.skipped, fmt.Sprintf("candidate %s (Yahoo %d) skipped: %s",
		candidate.Player.Name, candidate.Player.YahooPlayerID, reason))
}
