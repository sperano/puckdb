package winprob

import (
	"cmp"
	"fmt"
	"math"
	"slices"

	"github.com/sperano/puckdb/internal/canonhash"
	"github.com/sperano/puckdb/internal/replay"
)

// Dataset builds fixed-clock observations so games with more recorded events
// do not receive more weight. Terminal states are excluded from fitting.
func Dataset(season int32, timelines []replay.Timeline) (SeasonDataset, error) {
	dataset := SeasonDataset{Season: season}
	type identity struct {
		GameID int64
		Date   string
		Rows   []State
	}
	identities := make([]identity, 0, len(timelines))
	ordered := slices.Clone(timelines)
	slices.SortFunc(ordered, func(a, b replay.Timeline) int { return cmp.Compare(a.Game.ID, b.Game.ID) })
	for _, timeline := range ordered {
		if timeline.Game.Season != season || !eligibleTimeline(timeline) {
			continue
		}
		rows := fixedStates(timeline)
		if len(rows) == 0 {
			continue
		}
		dataset.Rows = append(dataset.Rows, rows...)
		dataset.Games++
		dataset.MaxDate = max(dataset.MaxDate, timeline.Game.Date)
		identities = append(identities, identity{GameID: timeline.Game.ID, Date: timeline.Game.Date, Rows: rows})
	}
	if len(dataset.Rows) == 0 {
		return dataset, ErrNoTrainingRows
	}
	var err error
	dataset.Hash, err = canonhash.Versioned(CalculationVersion, identities)
	if err != nil {
		return SeasonDataset{}, fmt.Errorf("hash win-probability dataset: %w", err)
	}
	return dataset, nil
}

func eligibleTimeline(timeline replay.Timeline) bool {
	if !timeline.Game.IsFinal() || timeline.Final.Derived == nil || !timeline.Final.Matches || len(timeline.Events) == 0 {
		return false
	}
	return timeline.Final.Derived.Home != timeline.Final.Derived.Away
}

func fixedStates(timeline replay.Timeline) []State {
	final := timeline.Final.Derived
	homeWin := final != nil && final.Home > final.Away
	rows := make([]State, 0, int(timeline.Duration/SnapshotSeconds)+1)
	for second := int32(0); second < timeline.Duration; second += SnapshotSeconds {
		state := stateAt(timeline, second)
		state.HomeWin = homeWin
		rows = append(rows, state)
	}
	return rows
}

func stateAt(timeline replay.Timeline, second int32) State {
	state := State{GameID: timeline.Game.ID, GameSecond: second}
	period := periodAt(timeline, second)
	if period != nil {
		state.Period = period.Number
		state.Overtime = period.Type == replay.PeriodOvertime || period.Type == replay.PeriodShootout
		state.Remaining = remaining(timeline, *period, second)
	}
	for _, event := range timeline.Events {
		if event.GameSecond > second {
			break
		}
		state.EventID, state.EventType, state.TeamID, state.Score = event.EventID, event.Type, event.TeamID, event.Score
		if event.Situation != nil {
			state.StrengthDiff = event.Situation.HomeSkaters - event.Situation.AwaySkaters
			state.StrengthKnown = true
		}
	}
	if segment := segmentAt(timeline, state.Period, second); segment != nil {
		state.StrengthDiff = int32(len(segment.Home.Skaters) - len(segment.Away.Skaters))
		state.StrengthKnown = true
	}
	return state
}

func periodAt(timeline replay.Timeline, second int32) *replay.Period {
	for i := range timeline.Periods {
		period := &timeline.Periods[i]
		if period.Type == replay.PeriodShootout {
			continue
		}
		if second >= period.Start && second < period.Start+period.End {
			return period
		}
	}
	if len(timeline.Periods) > 0 {
		for i := len(timeline.Periods) - 1; i >= 0; i-- {
			if timeline.Periods[i].Type != replay.PeriodShootout {
				return &timeline.Periods[i]
			}
		}
	}
	return nil
}

func remaining(timeline replay.Timeline, period replay.Period, second int32) int32 {
	clock := max(int32(0), second-period.Start)
	if period.Type == replay.PeriodOvertime {
		return max(int32(0), period.Length-clock)
	}
	remaining := max(int32(0), period.Length-clock)
	for _, later := range timeline.Periods {
		if later.Number > period.Number && later.Type == replay.PeriodRegulation {
			remaining += later.Length
		}
	}
	return remaining
}

func segmentAt(timeline replay.Timeline, period int32, second int32) *replay.Segment {
	periodStart := int32(0)
	periodEnd := int32(0)
	for _, item := range timeline.Periods {
		if item.Number == period {
			periodStart = item.Start
			periodEnd = item.End
			break
		}
	}
	clock := second - periodStart
	var ending *replay.Segment
	for i := range timeline.Segments {
		segment := &timeline.Segments[i]
		if segment.Period != period {
			continue
		}
		if clock >= segment.Start && clock < segment.End {
			return segment
		}
		if segment.End == clock {
			ending = segment
		}
	}
	if clock == periodEnd {
		return ending
	}
	return nil
}

func eventState(timeline replay.Timeline, event replay.Event) State {
	state := State{GameID: timeline.Game.ID, GameSecond: event.GameSecond, Period: event.Period,
		EventID: event.EventID, EventType: event.Type, TeamID: event.TeamID, Score: event.Score,
		Overtime: event.PeriodType == replay.PeriodOvertime || event.PeriodType == replay.PeriodShootout}
	if period := periodByNumber(timeline, event.Period); period != nil {
		state.Remaining = remaining(timeline, *period, event.GameSecond)
	}
	if event.Segment >= 0 && event.Segment < len(timeline.Segments) {
		segment := timeline.Segments[event.Segment]
		state.StrengthDiff = int32(len(segment.Home.Skaters) - len(segment.Away.Skaters))
		state.StrengthKnown = true
	} else if event.Situation != nil {
		state.StrengthDiff = event.Situation.HomeSkaters - event.Situation.AwaySkaters
		state.StrengthKnown = true
	}
	return state
}

func periodByNumber(timeline replay.Timeline, number int32) *replay.Period {
	for i := range timeline.Periods {
		if timeline.Periods[i].Number == number {
			return &timeline.Periods[i]
		}
	}
	return nil
}

func probabilityChange(before, after float64) float64 {
	if math.IsNaN(before) || math.IsNaN(after) {
		return 0
	}
	return after - before
}
