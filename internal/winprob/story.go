package winprob

import (
	"cmp"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/replay"
)

// BuildStory scores the current corrected replay. xg is keyed by event ID and
// is displayed as evidence only; Model.Predict never receives it.
func BuildStory(model Model, timeline replay.Timeline, xg map[int64]XGEvidence, coverage XGCoverage) (Story, error) {
	story := Story{ModelVersion: model.Version, ModelHash: model.Hash, XG: coverage,
		Points: []Point{}, TurningPoints: []TurningPoint{}}
	start := stateAt(timeline, 0)
	probability, err := model.Predict(start)
	if err != nil {
		return Story{}, err
	}
	story.Points = append(story.Points, point(start, -1, probability, false))
	previous := start
	for _, event := range timeline.Events {
		after := eventState(timeline, event)
		before := previous
		before.GameSecond, before.Period, before.Remaining, before.Overtime = after.GameSecond, after.Period, after.Remaining, after.Overtime
		beforeProbability, predictErr := model.Predict(before)
		if predictErr != nil {
			return Story{}, predictErr
		}
		afterProbability, predictErr := model.Predict(after)
		if predictErr != nil {
			return Story{}, predictErr
		}
		story.Points = append(story.Points, point(after, event.Seq, afterProbability, false))
		change := probabilityChange(beforeProbability, afterProbability)
		if math.Abs(change) >= DefaultTurningMin {
			turn := TurningPoint{Seq: event.Seq, EventID: event.EventID, GameSecond: event.GameSecond,
				Period: event.Period, EventType: event.Type, TeamID: event.TeamID, Score: event.Score,
				BeforeHome: beforeProbability, AfterHome: afterProbability, ChangeHome: change}
			if evidence, ok := xg[event.EventID]; ok {
				evidenceCopy := evidence
				turn.XG = &evidenceCopy
			}
			story.TurningPoints = append(story.TurningPoints, turn)
		}
		previous = after
	}
	appendTerminal(&story, timeline)
	story.TurningPoints = strongest(story.TurningPoints, DefaultTurningMax)
	return story, nil
}

func point(state State, seq int, probability float64, terminal bool) Point {
	return Point{Seq: seq, EventID: state.EventID, GameSecond: state.GameSecond, Period: state.Period,
		EventType: state.EventType, Score: state.Score, HomeProbability: probability, Terminal: terminal}
}

func appendTerminal(story *Story, timeline replay.Timeline) {
	if !eligibleTimeline(timeline) {
		return
	}
	final := *timeline.Final.Derived
	probability := 0.0
	if final.Home > final.Away {
		probability = 1
	}
	story.Points = append(story.Points, Point{Seq: len(timeline.Events), GameSecond: timeline.Duration,
		Period: timeline.Game.LastPeriod, EventType: "final", Score: final, HomeProbability: probability, Terminal: true})
}

func strongest(points []TurningPoint, limit int) []TurningPoint {
	ordered := slices.Clone(points)
	slices.SortFunc(ordered, func(a, b TurningPoint) int {
		if order := cmp.Compare(math.Abs(b.ChangeHome), math.Abs(a.ChangeHome)); order != 0 {
			return order
		}
		return cmp.Compare(a.Seq, b.Seq)
	})
	if len(ordered) > limit {
		ordered = ordered[:limit]
	}
	slices.SortFunc(ordered, func(a, b TurningPoint) int { return cmp.Compare(a.Seq, b.Seq) })
	return ordered
}
