package chemistry

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/replay"
)

const (
	secondsPerHour = 3600
	confidenceZ95  = 1.96
)

type gameInput struct {
	timeline  replay.Timeline
	teamID    int64
	teammates []int64
}

type accumulator struct {
	edge      Edge
	games     map[int64]bool
	opponents map[int64]int
}

func Explore(req Request, timelines []replay.Timeline, eligibleGames int) (Result, error) {
	if req.PlayerID <= 0 || req.Season <= 0 {
		return Result{}, fmt.Errorf("chemistry: player and season are required")
	}
	if req.Limit < 1 || req.Limit > MaxLimit {
		return Result{}, fmt.Errorf("chemistry: limit must be between 1 and %d", MaxLimit)
	}
	result := newResult(req, eligibleGames, len(timelines))
	inputs, candidates := chemistryInputs(req.PlayerID, timelines, &result.Coverage)
	byMate := make(map[int64]*accumulator, len(candidates))
	for _, teammate := range candidates {
		byMate[teammate] = &accumulator{edge: Edge{TeammateID: teammate}, games: map[int64]bool{}, opponents: map[int64]int{}}
	}
	for _, input := range inputs {
		accumulateGame(req.PlayerID, input, byMate)
	}
	result.Edges = finishEdges(byMate, req.Limit)
	result.Coverage.Partial = result.Coverage.ShiftGapGames > 0 || result.Coverage.EventGapGames > 0 ||
		result.Coverage.ShiftCoveredGames < eligibleGames || result.Coverage.EventCoveredGames < eligibleGames
	return result, nil
}

func newResult(req Request, eligible, loaded int) Result {
	return Result{
		PlayerID: req.PlayerID, Season: req.Season, AsOf: req.AsOf,
		CalculationVersion: CalculationVersion,
		Strength:           "even strength (5v5, 4v4 and 3v3; both goalies in)",
		Coverage:           Coverage{EligibleGames: eligible, TimelineGames: loaded},
		Uncertainty:        "Approximate 95% intervals use independent Poisson goal counts; they are unstable for short samples and do not model score, role or teammate selection.",
		Interpretation:     "Together/apart splits are descriptive associations. Do not interpret their differences as causal teammate effects.",
	}
}

func chemistryInputs(playerID int64, timelines []replay.Timeline, coverage *Coverage) ([]gameInput, []int64) {
	var inputs []gameInput
	candidateSet := map[int64]bool{}
	for _, timeline := range timelines {
		shiftGap := hasGap(timeline, replay.GapNoShiftChart)
		eventGap := hasGap(timeline, replay.GapNoPlayByPlay)
		if shiftGap {
			coverage.ShiftGapGames++
		}
		if eventGap {
			coverage.EventGapGames++
		} else if len(timeline.Events) > 0 {
			coverage.EventCoveredGames++
		}
		teamID, teammates, covered := playerTeam(timeline, playerID)
		if !covered {
			continue
		}
		if !shiftGap {
			coverage.ShiftCoveredGames++
		}
		for _, teammate := range teammates {
			candidateSet[teammate] = true
		}
		inputs = append(inputs, gameInput{timeline: timeline, teamID: teamID, teammates: teammates})
	}
	return inputs, sortedKeys(candidateSet)
}

func hasGap(timeline replay.Timeline, kind replay.GapKind) bool {
	return slices.ContainsFunc(timeline.Gaps, func(gap replay.Gap) bool { return gap.Kind == kind })
}

func sortedKeys(values map[int64]bool) []int64 {
	keys := make([]int64, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func playerTeam(timeline replay.Timeline, playerID int64) (int64, []int64, bool) {
	teammates := map[int64]bool{}
	var teamID int64
	for _, segment := range timeline.Segments {
		team, own, _, ok := playerSide(timeline.Game, segment, playerID)
		if !ok {
			continue
		}
		teamID = team
		if !evenStrength(segment) {
			continue
		}
		for _, teammate := range own.Skaters {
			if teammate != playerID {
				teammates[teammate] = true
			}
		}
	}
	return teamID, sortedKeys(teammates), teamID != 0
}

func accumulateGame(playerID int64, input gameInput, byMate map[int64]*accumulator) {
	events := eventsBySegment(input.timeline)
	for index, segment := range input.timeline.Segments {
		if !evenStrength(segment) {
			continue
		}
		own, opponent := sidesForTeam(input.timeline.Game, segment, input.teamID)
		playerOn := slices.Contains(own.Skaters, playerID)
		for teammate, acc := range byMate {
			mateOn := slices.Contains(own.Skaters, teammate)
			if !playerOn && !mateOn {
				continue
			}
			seconds := int(segment.End - segment.Start)
			split := selectSplit(acc, playerOn, mateOn)
			if split == nil {
				continue
			}
			split.TOISeconds += seconds
			if len(input.timeline.Events) > 0 {
				split.RateSeconds += seconds
				addEvents(split, events[index], input.teamID)
			}
			if playerOn && mateOn {
				acc.games[input.timeline.Game.ID] = true
				addContext(acc, input.timeline, index, seconds, opponent)
			}
		}
	}
}

func selectSplit(acc *accumulator, playerOn, mateOn bool) *Split {
	switch {
	case playerOn && mateOn:
		return &acc.edge.Together
	case playerOn:
		return &acc.edge.PlayerApart
	case mateOn:
		return &acc.edge.TeammateApart
	default:
		return nil
	}
}

func addContext(acc *accumulator, timeline replay.Timeline, segmentIndex, seconds int, opponent replay.OnIce) {
	segment := timeline.Segments[segmentIndex]
	if timeline.Game.HomeTeamID == playerTeamID(timeline.Game, segment, acc.edge.TeammateID) {
		acc.edge.HomeTOIShare += float64(seconds)
	}
	for _, id := range opponent.Skaters {
		acc.opponents[id] += seconds
	}
	for _, event := range timeline.Events {
		if event.Segment != segmentIndex || event.Type != "faceoff" || event.Location == nil {
			continue
		}
		zone := perspectiveZone(event, playerTeamID(timeline.Game, segment, acc.edge.TeammateID))
		switch zone {
		case "O":
			acc.edge.OffensiveStarts++
		case "D":
			acc.edge.DefensiveStarts++
		case "N":
			acc.edge.NeutralStarts++
		}
	}
}

func playerTeamID(game replay.Game, segment replay.Segment, playerID int64) int64 {
	if slices.Contains(segment.Home.Skaters, playerID) {
		return game.HomeTeamID
	}
	if slices.Contains(segment.Away.Skaters, playerID) {
		return game.AwayTeamID
	}
	return 0
}

func perspectiveZone(event replay.Event, teamID int64) string {
	if event.TeamID == nil || event.Location == nil {
		return ""
	}
	if *event.TeamID == teamID {
		return event.Location.Zone
	}
	if event.Location.Zone == "O" {
		return "D"
	}
	if event.Location.Zone == "D" {
		return "O"
	}
	return event.Location.Zone
}

func eventsBySegment(timeline replay.Timeline) map[int][]replay.Event {
	result := map[int][]replay.Event{}
	for _, event := range timeline.Events {
		if event.Segment >= 0 {
			result[event.Segment] = append(result[event.Segment], event)
		}
	}
	return result
}

func addEvents(split *Split, events []replay.Event, teamID int64) {
	for _, event := range events {
		if event.TeamID == nil {
			continue
		}
		forTeam := *event.TeamID == teamID
		if event.Type == "goal" {
			if forTeam {
				split.GoalsFor++
			} else {
				split.GoalsAgainst++
			}
		}
		if shotAttempt(event.Type) {
			if forTeam {
				split.ShotAttemptsFor++
			} else {
				split.ShotAttemptsAgainst++
			}
		}
	}
}

func shotAttempt(kind string) bool {
	return kind == "goal" || kind == "shot-on-goal" || kind == "missed-shot" || kind == "blocked-shot"
}

func evenStrength(segment replay.Segment) bool {
	return len(segment.Home.Goalies) == 1 && len(segment.Away.Goalies) == 1 &&
		len(segment.Home.Skaters) >= 3 && len(segment.Home.Skaters) <= 5 &&
		len(segment.Home.Skaters) == len(segment.Away.Skaters)
}

func playerSide(game replay.Game, segment replay.Segment, playerID int64) (int64, replay.OnIce, replay.OnIce, bool) {
	if slices.Contains(segment.Home.Skaters, playerID) {
		return game.HomeTeamID, segment.Home, segment.Away, true
	}
	if slices.Contains(segment.Away.Skaters, playerID) {
		return game.AwayTeamID, segment.Away, segment.Home, true
	}
	return 0, replay.OnIce{}, replay.OnIce{}, false
}

func sidesForTeam(game replay.Game, segment replay.Segment, teamID int64) (replay.OnIce, replay.OnIce) {
	if teamID == game.HomeTeamID {
		return segment.Home, segment.Away
	}
	return segment.Away, segment.Home
}

func finishEdges(byMate map[int64]*accumulator, limit int) []Edge {
	edges := make([]Edge, 0, len(byMate))
	for _, acc := range byMate {
		if acc.edge.Together.TOISeconds == 0 {
			continue
		}
		finishEdge(acc)
		edges = append(edges, acc.edge)
	}
	slices.SortFunc(edges, func(a, b Edge) int {
		return cmp.Or(cmp.Compare(b.Together.TOISeconds, a.Together.TOISeconds), cmp.Compare(a.TeammateID, b.TeammateID))
	})
	return edges[:min(limit, len(edges))]
}

func finishEdge(acc *accumulator) {
	acc.edge.GamesTogether = len(acc.games)
	finishSplit(&acc.edge.Together)
	finishSplit(&acc.edge.PlayerApart)
	finishSplit(&acc.edge.TeammateApart)
	playerTotal := acc.edge.Together.TOISeconds + acc.edge.PlayerApart.TOISeconds
	if playerTotal > 0 {
		acc.edge.SharedTOIShare = float64(acc.edge.Together.TOISeconds) / float64(playerTotal)
	}
	if acc.edge.Together.TOISeconds > 0 {
		acc.edge.HomeTOIShare /= float64(acc.edge.Together.TOISeconds)
	}
	for opponent, seconds := range acc.opponents {
		if seconds > acc.edge.TopOpponentSeconds || seconds == acc.edge.TopOpponentSeconds && opponent < acc.edge.TopOpponentID {
			acc.edge.TopOpponentID, acc.edge.TopOpponentSeconds = opponent, seconds
		}
	}
	acc.edge.Sample = "ok"
	if acc.edge.Together.RateSeconds < LowSampleSeconds || acc.edge.PlayerApart.RateSeconds < LowSampleSeconds {
		acc.edge.Sample = "low"
	}
	addDifference(&acc.edge)
}

func finishSplit(split *Split) {
	split.GoalsForPer60 = rate(split.GoalsFor, split.RateSeconds)
	split.GoalsAgainstPer60 = rate(split.GoalsAgainst, split.RateSeconds)
	split.ShotAttemptsForPer60 = rate(split.ShotAttemptsFor, split.RateSeconds)
	split.ShotAttemptsAgainstPer60 = rate(split.ShotAttemptsAgainst, split.RateSeconds)
}

func rate(count, seconds int) *float64 {
	if seconds == 0 {
		return nil
	}
	value := float64(count) * secondsPerHour / float64(seconds)
	return &value
}

func addDifference(edge *Edge) {
	if edge.Together.RateSeconds == 0 || edge.PlayerApart.RateSeconds == 0 {
		return
	}
	togetherHours := float64(edge.Together.RateSeconds) / secondsPerHour
	apartHours := float64(edge.PlayerApart.RateSeconds) / secondsPerHour
	togetherNet := float64(edge.Together.GoalsFor-edge.Together.GoalsAgainst) / togetherHours
	apartNet := float64(edge.PlayerApart.GoalsFor-edge.PlayerApart.GoalsAgainst) / apartHours
	difference := togetherNet - apartNet
	se := math.Sqrt(float64(edge.Together.GoalsFor+edge.Together.GoalsAgainst)/(togetherHours*togetherHours) +
		float64(edge.PlayerApart.GoalsFor+edge.PlayerApart.GoalsAgainst)/(apartHours*apartHours))
	low, high := difference-confidenceZ95*se, difference+confidenceZ95*se
	edge.NetGoalRateDifference, edge.NetGoalRateLow95, edge.NetGoalRateHigh95 = &difference, &low, &high
}
