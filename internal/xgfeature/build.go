package xgfeature

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/sperano/puckdb/internal/canonhash"
)

type placedEvent struct {
	raw   RawEvent
	clock *int32
}

// Build produces one row per deduplicated candidate, including excluded rows.
// Games and events are sorted canonically; only duplicate corrections depend
// on input order. Conflicting headers for the same game are rejected.
func Build(inputs []Input) (Dataset, error) {
	games, err := mergeGames(inputs)
	if err != nil {
		return Dataset{}, err
	}
	d := Dataset{Version: Version, Rows: []Row{}, Coverage: []Coverage{}}
	for _, input := range games {
		d.Rows = append(d.Rows, buildGame(input)...)
		d.SourceMaxGameDate = max(d.SourceMaxGameDate, input.Game.Date)
	}
	d.Coverage = coverage(d.Rows)
	identity := struct {
		Version           string     `json:"version"`
		SourceMaxGameDate string     `json:"sourceMaxGameDate"`
		Rows              []Row      `json:"rows"`
		Coverage          []Coverage `json:"coverage"`
	}{Version, d.SourceMaxGameDate, d.Rows, d.Coverage}
	d.SourceHash, err = canonhash.Versioned(Version, identity)
	if err != nil {
		return Dataset{}, fmt.Errorf("hash xg feature dataset: %w", err)
	}
	return d, nil
}

func mergeGames(inputs []Input) ([]Input, error) {
	byID := map[int64]Input{}
	for _, input := range inputs {
		old, ok := byID[input.Game.ID]
		if ok && old.Game != input.Game {
			return nil, fmt.Errorf("conflicting headers for game %d", input.Game.ID)
		}
		old.Game = input.Game
		old.Events = append(old.Events, input.Events...)
		byID[input.Game.ID] = old
	}
	games := make([]Input, 0, len(byID))
	for _, input := range byID {
		games = append(games, input)
	}
	slices.SortFunc(games, func(a, b Input) int { return cmp.Compare(a.Game.ID, b.Game.ID) })
	return games, nil
}

func buildGame(input Input) []Row {
	events := orderEvents(input.Game, input.Events)
	rows := []Row{}
	var previous *placedEvent
	for i := range events {
		current := &events[i]
		if previous != nil && previous.raw.Period != current.raw.Period {
			previous = nil
		}
		if candidate(current.raw.Type) {
			row := makeRow(input.Game, *current)
			if timedEvent(*current) {
				row.Prior = priorFeatures(previous, *current, row.Location, row.AttackDirection)
			}
			rows = append(rows, row)
		}
		if timedEvent(*current) {
			previous = current
		}
	}
	return rows
}

func timedEvent(event placedEvent) bool {
	return event.clock != nil && event.raw.Period > 0 &&
		(event.raw.PeriodType == "REG" || event.raw.PeriodType == "OT")
}

func orderEvents(game Game, events []RawEvent) []placedEvent {
	unique := map[int64]RawEvent{}
	for _, event := range events {
		unique[event.EventID] = event
	}
	ordered := make([]placedEvent, 0, len(unique))
	for _, event := range unique {
		ordered = append(ordered, placedEvent{event, eventClock(game, event)})
	}
	slices.SortFunc(ordered, compareEvents)
	return ordered
}

func compareEvents(a, b placedEvent) int {
	if c := cmp.Compare(a.raw.Period, b.raw.Period); c != 0 {
		return c
	}
	if a.clock == nil && b.clock != nil {
		return 1
	}
	if a.clock != nil && b.clock == nil {
		return -1
	}
	if a.clock != nil && b.clock != nil && *a.clock != *b.clock {
		return cmp.Compare(*a.clock, *b.clock)
	}
	return cmp.Or(cmp.Compare(a.raw.SortOrder, b.raw.SortOrder), cmp.Compare(a.raw.EventID, b.raw.EventID))
}

func candidate(eventType string) bool {
	return eventType == "goal" || eventType == "shot-on-goal" || eventType == "missed-shot"
}

func coverage(rows []Row) []Coverage {
	type key struct {
		season, period int32
		team           int64
	}
	cells := map[key]Coverage{}
	for _, row := range rows {
		k := key{season: row.Season, period: row.Period}
		if row.TeamID != nil {
			k.team = *row.TeamID
		}
		cell := cells[k]
		cell.Season, cell.TeamID, cell.Period = k.season, k.team, k.period
		cell.Attempts++
		if validPoint(row.RawX, row.RawY) != nil {
			cell.WithCoordinates++
		}
		if row.AttackDirection != nil {
			cell.WithDirection++
		}
		if row.Eligible {
			cell.Eligible++
		}
		cells[k] = cell
	}
	result := make([]Coverage, 0, len(cells))
	for _, cell := range cells {
		result = append(result, cell)
	}
	slices.SortFunc(result, func(a, b Coverage) int {
		return cmp.Or(cmp.Compare(a.Season, b.Season), cmp.Compare(a.TeamID, b.TeamID), cmp.Compare(a.Period, b.Period))
	})
	return result
}
