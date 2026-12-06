package documentary

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"time"
)

const (
	PerspectiveKnownAtTime = "known_at_time"
	PerspectiveHindsight   = "hindsight"
)

// Category describes how one league category is calculated from production
// components. Ratio categories aggregate their components before dividing.
type Category struct {
	ID          int32
	Label       string
	Direction   string
	Component   string
	Numerator   string
	Denominator string
	Scale       float64
}

// Standing is one team's official Yahoo rank in a captured snapshot.
type Standing struct {
	Date      time.Time
	TeamID    int32
	Rank      int32
	SourceKey string
}

// Move is one acquired player's destination in a pickup or trade.
type Move struct {
	Key      string
	Type     string
	At       time.Time
	Date     time.Time
	PlayerID int32
	TeamID   int32
}

// DailyProduction is one player's NHL production on one roster day.
type DailyProduction struct {
	Date            time.Time
	TeamID          int32
	PlayerID        int32
	Slot            string
	Active          bool
	RosterAmbiguous bool
	Components      map[string]float64
	SourceKeys      []string
}

// TurningPointInput is the evidence and exact category rules used by Analyze.
type TurningPointInput struct {
	Through    time.Time
	Categories []Category
	Standings  []Standing
	Moves      []Move
	Production []DailyProduction
}

// CategoryTotal is one aggregate under a league category's exact formula.
// Value is nil when a ratio has no denominator.
type CategoryTotal struct {
	CategoryID  int32    `json:"category_id"`
	Label       string   `json:"label"`
	Direction   string   `json:"direction,omitempty"`
	Value       *float64 `json:"value,omitempty"`
	Numerator   float64  `json:"numerator,omitempty"`
	Denominator float64  `json:"denominator,omitempty"`
}

// StandingSwing is an official rank change, not a causal claim.
type StandingSwing struct {
	Date         string   `json:"date"`
	PreviousDate string   `json:"previous_date"`
	TeamID       int32    `json:"team_id"`
	PreviousRank int32    `json:"previous_rank"`
	Rank         int32    `json:"rank"`
	Places       int32    `json:"places"`
	Tied         bool     `json:"tied,omitempty"`
	SourceKeys   []string `json:"source_keys,omitempty"`
	Perspective  string   `json:"perspective"`
}

// ProductionAttribution is production observed after one decision or left on
// the bench. It describes hindsight through the report cutoff.
type ProductionAttribution struct {
	MoveKey      string          `json:"move_key,omitempty"`
	MoveType     string          `json:"move_type,omitempty"`
	DecisionDate string          `json:"decision_date,omitempty"`
	TeamID       int32           `json:"team_id"`
	PlayerID     int32           `json:"player_id"`
	From         string          `json:"from"`
	Through      string          `json:"through"`
	Days         int             `json:"days"`
	Categories   []CategoryTotal `json:"categories"`
	SourceKeys   []string        `json:"source_keys,omitempty"`
	Perspective  string          `json:"perspective"`
}

// RosterAmbiguity reports production excluded because its roster assignment
// cannot be established uniquely.
type RosterAmbiguity struct {
	Date       string   `json:"date"`
	PlayerID   int32    `json:"player_id"`
	TeamIDs    []int32  `json:"team_ids"`
	Slots      []string `json:"slots"`
	SourceKeys []string `json:"source_keys,omitempty"`
}

// TurningPoints separates date-known standings evidence from hindsight
// production attribution.
type TurningPoints struct {
	Through           string                  `json:"through"`
	StandingsSwings   []StandingSwing         `json:"standings_swings"`
	MoveProduction    []ProductionAttribution `json:"move_production"`
	BenchProduction   []ProductionAttribution `json:"bench_production"`
	RosterAmbiguities []RosterAmbiguity       `json:"roster_ambiguities"`
}

// Analyze calculates descriptive turning points through the supplied cutoff.
func Analyze(in TurningPointInput) (TurningPoints, error) {
	through := day(in.Through)
	if through.IsZero() {
		return TurningPoints{}, fmt.Errorf("turning-point cutoff is required")
	}
	if err := validateCategories(in.Categories); err != nil {
		return TurningPoints{}, err
	}
	report := TurningPoints{Through: dateText(through)}
	report.StandingsSwings = standingsSwings(in.Standings, through)
	production, ambiguities := unambiguousProduction(in.Production, through)
	report.RosterAmbiguities = ambiguities
	report.MoveProduction, report.BenchProduction = productionAttributions(in.Categories, in.Moves, production, through)
	return report, nil
}

func validateCategories(categories []Category) error {
	seen := make(map[int32]bool, len(categories))
	for _, category := range categories {
		if seen[category.ID] {
			return fmt.Errorf("category %d is duplicated", category.ID)
		}
		seen[category.ID] = true
		ratio := category.Numerator != "" || category.Denominator != ""
		if ratio && (category.Numerator == "" || category.Denominator == "") {
			return fmt.Errorf("category %d ratio requires numerator and denominator", category.ID)
		}
		if !ratio && category.Component == "" {
			return fmt.Errorf("category %d requires a component", category.ID)
		}
	}
	return nil
}

func standingsSwings(rows []Standing, through time.Time) []StandingSwing {
	filtered := slices.DeleteFunc(slices.Clone(rows), func(row Standing) bool {
		return row.Date.IsZero() || day(row.Date).After(through) || row.Rank < 1
	})
	sort.Slice(filtered, func(i, j int) bool {
		return dateTeamLess(filtered[i].Date, filtered[i].TeamID, filtered[j].Date, filtered[j].TeamID)
	})
	ties := standingTies(filtered)
	previous := make(map[int32]Standing)
	result := make([]StandingSwing, 0)
	for _, row := range filtered {
		prior, found := previous[row.TeamID]
		previous[row.TeamID] = row
		if !found || prior.Rank == row.Rank || day(prior.Date).Equal(day(row.Date)) {
			continue
		}
		sources := compactStrings(prior.SourceKey, row.SourceKey)
		result = append(result, StandingSwing{Date: dateText(day(row.Date)), PreviousDate: dateText(day(prior.Date)),
			TeamID: row.TeamID, PreviousRank: prior.Rank, Rank: row.Rank, Places: prior.Rank - row.Rank,
			Tied: ties[standingTieKey(row)] || ties[standingTieKey(prior)], SourceKeys: sources,
			Perspective: PerspectiveKnownAtTime})
	}
	return result
}

func compactStrings(values ...string) []string {
	values = slices.DeleteFunc(values, func(value string) bool { return value == "" })
	slices.Sort(values)
	return slices.Compact(values)
}

func dateTeamLess(a time.Time, aTeam int32, b time.Time, bTeam int32) bool {
	if !day(a).Equal(day(b)) {
		return day(a).Before(day(b))
	}
	return aTeam < bTeam
}

func standingTies(rows []Standing) map[string]bool {
	counts := make(map[string]int)
	for _, row := range rows {
		counts[standingTieKey(row)]++
	}
	ties := make(map[string]bool)
	for key, count := range counts {
		ties[key] = count > 1
	}
	return ties
}

func standingTieKey(row Standing) string {
	return fmt.Sprintf("%s/%d", dateText(day(row.Date)), row.Rank)
}

type productionDayKey struct {
	date     string
	playerID int32
}

func unambiguousProduction(rows []DailyProduction, through time.Time) ([]DailyProduction, []RosterAmbiguity) {
	groups := make(map[productionDayKey][]DailyProduction)
	for _, row := range rows {
		if row.Date.IsZero() || day(row.Date).After(through) {
			continue
		}
		key := productionDayKey{date: dateText(day(row.Date)), playerID: row.PlayerID}
		groups[key] = append(groups[key], row)
	}
	keys := sortedProductionKeys(groups)
	kept := make([]DailyProduction, 0)
	ambiguities := make([]RosterAmbiguity, 0)
	for _, key := range keys {
		group := groups[key]
		if len(group) == 1 && !group[0].RosterAmbiguous {
			kept = append(kept, group[0])
			continue
		}
		ambiguities = append(ambiguities, ambiguityOf(key, group))
	}
	return kept, ambiguities
}

func sortedProductionKeys(groups map[productionDayKey][]DailyProduction) []productionDayKey {
	keys := make([]productionDayKey, 0, len(groups))
	for key := range groups {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b productionDayKey) int {
		if order := cmp.Compare(a.date, b.date); order != 0 {
			return order
		}
		return cmp.Compare(a.playerID, b.playerID)
	})
	return keys
}

func ambiguityOf(key productionDayKey, rows []DailyProduction) RosterAmbiguity {
	result := RosterAmbiguity{Date: key.date, PlayerID: key.playerID}
	for _, row := range rows {
		result.TeamIDs = append(result.TeamIDs, row.TeamID)
		result.Slots = append(result.Slots, row.Slot)
		result.SourceKeys = append(result.SourceKeys, row.SourceKeys...)
	}
	slices.Sort(result.TeamIDs)
	result.TeamIDs = slices.Compact(result.TeamIDs)
	slices.Sort(result.Slots)
	result.Slots = slices.Compact(result.Slots)
	slices.Sort(result.SourceKeys)
	result.SourceKeys = slices.Compact(result.SourceKeys)
	return result
}
