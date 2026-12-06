package documentary

import (
	"cmp"
	"slices"
	"sort"
	"time"
)

type attributionKey struct {
	moveKey  string
	moveType string
	moveAt   time.Time
	moveDate time.Time
	teamID   int32
	playerID int32
}

type productionGroup struct {
	key        attributionKey
	from       time.Time
	through    time.Time
	days       int
	components map[string]float64
	sources    []string
}

func productionAttributions(categories []Category, moves []Move, rows []DailyProduction, through time.Time) ([]ProductionAttribution, []ProductionAttribution) {
	sortedMoves := sortedMovesThrough(moves, through)
	moveGroups := make(map[attributionKey]*productionGroup)
	benchGroups := make(map[attributionKey]*productionGroup)
	for _, row := range rows {
		if row.Active {
			move := latestMove(row, sortedMoves)
			if move == nil {
				continue
			}
			key := attributionKey{moveKey: move.Key, moveType: move.Type, moveAt: move.At,
				moveDate: moveDay(*move),
				teamID:   row.TeamID, playerID: row.PlayerID}
			addProduction(moveGroups, key, row)
			continue
		}
		key := attributionKey{teamID: row.TeamID, playerID: row.PlayerID}
		addProduction(benchGroups, key, row)
	}
	return attributions(categories, moveGroups), attributions(categories, benchGroups)
}

func sortedMovesThrough(moves []Move, through time.Time) []Move {
	result := slices.DeleteFunc(slices.Clone(moves), func(move Move) bool {
		return move.At.IsZero() || moveDay(move).After(through) || move.TeamID == 0
	})
	sort.Slice(result, func(i, j int) bool {
		if !result[i].At.Equal(result[j].At) {
			return result[i].At.Before(result[j].At)
		}
		return result[i].Key < result[j].Key
	})
	return result
}

func latestMove(row DailyProduction, moves []Move) *Move {
	var found *Move
	productionDate := day(row.Date)
	for i := range moves {
		move := &moves[i]
		if move.PlayerID != row.PlayerID || move.TeamID != row.TeamID || moveDay(*move).After(productionDate) {
			continue
		}
		if found == nil || move.At.After(found.At) || (move.At.Equal(found.At) && move.Key > found.Key) {
			found = move
		}
	}
	return found
}

func moveDay(move Move) time.Time {
	if !move.Date.IsZero() {
		return day(move.Date)
	}
	return day(move.At)
}

func addProduction(groups map[attributionKey]*productionGroup, key attributionKey, row DailyProduction) {
	group := groups[key]
	if group == nil {
		group = &productionGroup{key: key, from: day(row.Date), components: make(map[string]float64)}
		groups[key] = group
	}
	group.days++
	if d := day(row.Date); d.After(group.through) {
		group.through = d
	}
	for component, value := range row.Components {
		group.components[component] += value
	}
	group.sources = append(group.sources, row.SourceKeys...)
}

func attributions(categories []Category, groups map[attributionKey]*productionGroup) []ProductionAttribution {
	result := make([]ProductionAttribution, 0, len(groups))
	for _, group := range groups {
		slices.Sort(group.sources)
		result = append(result, ProductionAttribution{MoveKey: group.key.moveKey, MoveType: group.key.moveType,
			DecisionDate: optionalDateText(group.key.moveDate), TeamID: group.key.teamID, PlayerID: group.key.playerID,
			From: dateText(group.from), Through: dateText(group.through), Days: group.days,
			Categories: categoryTotals(categories, group.components), SourceKeys: slices.Compact(group.sources),
			Perspective: PerspectiveHindsight})
	}
	slices.SortFunc(result, compareAttribution)
	return result
}

func optionalDateText(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return dateText(day(value))
}

func compareAttribution(a, b ProductionAttribution) int {
	if order := cmp.Compare(a.From, b.From); order != 0 {
		return order
	}
	if order := cmp.Compare(a.TeamID, b.TeamID); order != 0 {
		return order
	}
	if order := cmp.Compare(a.PlayerID, b.PlayerID); order != 0 {
		return order
	}
	return cmp.Compare(a.MoveKey, b.MoveKey)
}

func categoryTotals(categories []Category, components map[string]float64) []CategoryTotal {
	result := make([]CategoryTotal, 0, len(categories))
	for _, category := range categories {
		total := CategoryTotal{CategoryID: category.ID, Label: category.Label, Direction: category.Direction}
		if category.Numerator == "" {
			value := components[category.Component]
			total.Value = &value
		} else {
			total.Numerator = components[category.Numerator]
			total.Denominator = components[category.Denominator]
			if total.Denominator != 0 {
				value := total.Numerator / total.Denominator * category.Scale
				total.Value = &value
			}
		}
		result = append(result, total)
	}
	slices.SortFunc(result, func(a, b CategoryTotal) int { return cmp.Compare(a.CategoryID, b.CategoryID) })
	return result
}
