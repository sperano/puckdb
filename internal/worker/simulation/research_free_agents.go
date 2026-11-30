package simulation

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sperano/puckdb/internal/matching"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// free_agents position filters beyond the NHL positions.
const (
	positionFilterForward = "F"
	positionFilterSkater  = "SKATER"
)

// free_agents windows.
const (
	windowSeason = "season"
	windowRecent = "recent"
)

// free_agents sort keys.
const (
	sortPoints       = "points"
	sortGoals        = "goals"
	sortAssists      = "assists"
	sortPPP          = "ppp"
	sortSOG          = "sog"
	sortPIM          = "pim"
	sortPlusMinus    = "plus_minus"
	sortGames        = "games"
	sortWins         = "wins"
	sortGAA          = "gaa"
	sortSavePct      = "save_pct"
	sortGoalsAgainst = "goals_against"
)

// freeAgentSort is how one sort key orders players: descending unless
// ascending (lower is better); a player without a game in the window
// goes last on a rate or a lower-is-better key, whose 0 would read as
// the best value.
type freeAgentSort struct {
	ascending       bool
	unplayedLast    bool
	defaultForGroup bool
}

var skaterSorts = map[string]freeAgentSort{
	sortPoints: {defaultForGroup: true}, sortGoals: {}, sortAssists: {}, sortPPP: {},
	sortSOG: {}, sortPIM: {}, sortPlusMinus: {}, sortGames: {},
}

var goalieSorts = map[string]freeAgentSort{
	sortWins: {defaultForGroup: true}, sortGames: {},
	sortGAA:          {ascending: true, unplayedLast: true},
	sortSavePct:      {unplayedLast: true},
	sortGoalsAgainst: {ascending: true, unplayedLast: true},
}

// allFreeAgentSorts lists every sort key, skaters' then goalies', each
// once, in a fixed order (the tool schema's enum).
func allFreeAgentSorts() []string {
	return []string{sortPoints, sortGoals, sortAssists, sortPPP, sortSOG, sortPIM, sortPlusMinus, sortGames,
		sortWins, sortGAA, sortSavePct, sortGoalsAgainst}
}

func skaterKeys(l researchSkaterLine) map[string]float64 {
	return map[string]float64{
		sortPoints: float64(l.PTS), sortGoals: float64(l.G), sortAssists: float64(l.A), sortPPP: float64(l.PPP),
		sortSOG: float64(l.SOG), sortPIM: float64(l.PIM), sortPlusMinus: float64(l.PlusMinus), sortGames: float64(l.GP),
	}
}

func goalieKeys(l researchGoalieLine) map[string]float64 {
	return map[string]float64{
		sortWins: float64(l.W), sortGames: float64(l.GP), sortGAA: l.GAA,
		sortSavePct: l.SVPct, sortGoalsAgainst: float64(l.GA),
	}
}

// freeAgentQuery is a validated free_agents call.
type freeAgentQuery struct {
	position   string
	name       string
	sortBy     string
	sort       freeAgentSort
	window     string
	recentDays int32
	limit      int32
	offset     int32
}

func parseFreeAgentQuery(a FreeAgentsArgs) (freeAgentQuery, error) {
	q := freeAgentQuery{position: a.Position, window: windowSeason}
	sorts := skaterSorts
	switch a.Position {
	case "C", "LW", "RW", "D", positionFilterForward, positionFilterSkater:
	case "G":
		sorts = goalieSorts
	default:
		return q, argErrorf("position must be one of C, LW, RW, D, F, SKATER, G (got %q)", a.Position)
	}
	if a.Name != nil {
		q.name = strings.TrimSpace(*a.Name)
		if utf8.RuneCountInString(q.name) > maxFreeAgentNameRune {
			return q, argErrorf("name must be at most %d characters", maxFreeAgentNameRune)
		}
	}
	if err := q.pickSort(a.SortBy, sorts); err != nil {
		return q, err
	}
	if a.Window != nil {
		if *a.Window != windowSeason && *a.Window != windowRecent {
			return q, argErrorf("window must be %s or %s (got %q)", windowSeason, windowRecent, *a.Window)
		}
		q.window = *a.Window
	}
	var err error
	if q.recentDays, err = boundedInt("recent_days", a.RecentDays, defaultRecentDays, 1, maxRecentDays); err != nil {
		return q, err
	}
	if q.limit, err = boundedInt("limit", a.Limit, defaultFreeAgentRows, 1, maxFreeAgentRows); err != nil {
		return q, err
	}
	if q.offset, err = boundedInt("offset", a.Offset, 0, 0, maxFreeAgentOffset); err != nil {
		return q, err
	}
	return q, nil
}

// pickSort sets the sort key: the group's default when absent, and only
// a key of the position's group (skater or goalie).
func (q *freeAgentQuery) pickSort(sortBy *string, sorts map[string]freeAgentSort) error {
	if sortBy == nil {
		for key, s := range sorts {
			if s.defaultForGroup {
				q.sortBy, q.sort = key, s
			}
		}
		return nil
	}
	s, ok := sorts[*sortBy]
	if !ok {
		valid := make([]string, 0, len(sorts))
		for _, key := range allFreeAgentSorts() {
			if _, ok := sorts[key]; ok {
				valid = append(valid, key)
			}
		}
		return argErrorf("sort_by for position %s must be one of %s (got %q)", q.position, strings.Join(valid, ", "), *sortBy)
	}
	q.sortBy, q.sort = *sortBy, s
	return nil
}

// matchesPosition reports whether p belongs to the position filter.
// Players whose position fits no slot (NULL, F) never match: they cannot
// be slotted, as in the daily context's top_free_agents.
func (q freeAgentQuery) matchesPosition(p sqlcdb.Player) bool {
	if q.position == "G" {
		return isGoalie(p)
	}
	pos, ok := skaterDraftPosition(p)
	if !ok {
		return false
	}
	switch q.position {
	case positionFilterSkater:
		return true
	case positionFilterForward:
		return pos != "D"
	default:
		return pos == q.position
	}
}

type freeAgentRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position string `json:"position"`
	Season   any    `json:"season"`
	Recent   any    `json:"recent"`
}

func (r researcher) listFreeAgents(ctx context.Context, a FreeAgentsArgs) (string, error) {
	q, err := parseFreeAgentQuery(a)
	if err != nil {
		return "", err
	}
	ids := r.freeAgents()
	players, err := loadPlayersByIDs(ctx, r.q, ids)
	if err != nil {
		return "", fmt.Errorf("simulation: research free agent players: %w", err)
	}
	needle := matching.NormalizeName(q.name)
	var matched []int64
	for _, id := range ids {
		p, ok := players[id]
		if ok && q.matchesPosition(p) && strings.Contains(matching.NormalizeName(playerName(p)), needle) {
			matched = append(matched, id)
		}
	}
	lines, err := r.statLines(ctx, matched, players, q.recentDays)
	if err != nil {
		return "", err
	}
	sortFreeAgents(matched, lines, q)
	page := matched[min(int(q.offset), len(matched)):min(int(q.offset+q.limit), len(matched))]
	out := make([]freeAgentRow, 0, len(page))
	for _, id := range page {
		p := players[id]
		out = append(out, freeAgentRow{
			ID: id, Name: playerName(p), Position: pgconv.FormatPlayerPosition(p.Position),
			Season: lines[id].season, Recent: lines[id].recent,
		})
	}
	return capRows(out, func(kept []freeAgentRow, omitted int) any {
		return struct {
			AsOf         string         `json:"as_of"`
			Position     string         `json:"position"`
			SortBy       string         `json:"sort_by"`
			Window       string         `json:"window"`
			RecentDays   int32          `json:"recent_days"`
			TotalMatches int            `json:"total_matches"`
			Offset       int32          `json:"offset"`
			Players      []freeAgentRow `json:"players"`
			Omitted      int            `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), q.position, q.sortBy, q.window, q.recentDays, len(matched), q.offset, kept, omitted}
	})
}

// sortFreeAgents orders ids by the query's key in its window, players
// without a game in that window last when the key says so, ties by the
// lower ID so the order is deterministic.
func sortFreeAgents(ids []int64, lines map[int64]statLine, q freeAgentQuery) {
	keys := func(id int64) map[string]float64 {
		if q.window == windowRecent {
			return lines[id].recentKeys
		}
		return lines[id].seasonKeys
	}
	slices.SortFunc(ids, func(a, b int64) int {
		ka, kb := keys(a), keys(b)
		if q.sort.unplayedLast {
			pa, pb := ka[sortGames] > 0, kb[sortGames] > 0
			if pa != pb {
				if pa {
					return -1
				}
				return 1
			}
		}
		va, vb := ka[q.sortBy], kb[q.sortBy]
		if va != vb {
			if (va < vb) == q.sort.ascending {
				return -1
			}
			return 1
		}
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	})
}
