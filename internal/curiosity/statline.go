package curiosity

import (
	"fmt"
	"sort"
	"time"
)

// StatLinesVersion versions the stat line definitions.
const StatLinesVersion = "stat-lines-v1"

// MaxStatConditions is the most conditions one stat line query combines.
const MaxStatConditions = 4

// maxStatValue bounds a condition's value (TOI seconds are the largest).
const maxStatValue = 10000

// Role is whose box-score row a stat line reads.
type Role string

const (
	// RoleSkater reads game_skater_stats.
	RoleSkater Role = "skater"
	// RoleGoalie reads game_goalie_stats appearances (time on ice > 0).
	RoleGoalie Role = "goalie"
)

// statDef is one stat a condition may name: its role, SQL expression over
// the row s, and the first season it is recorded in (regular season; the
// playoffs share the box-score rows).
type statDef struct {
	role         Role
	expr         string
	coveredFrom  int
	displayOrder int
}

// shutoutSQL is 1 when the goalie is his team's only goalie with time on
// ice and allowed no goal: a shared shutout credits nobody.
const shutoutSQL = `(CASE WHEN s.goals_against = 0 AND NOT EXISTS (
  SELECT 1 FROM game_goalie_stats o WHERE o.game_id = s.game_id AND o.team_id = s.team_id
    AND o.player_id <> s.player_id AND o.toi_seconds > 0) THEN 1 ELSE 0 END)`

// Coverage starts of the box-score stats (first season with a non-zero
// value, measured on production 2026-12-07).
const (
	statsFrom1917 = 19171918
	statsFrom1955 = 19551956
	statsFrom1959 = 19591960
	statsFrom1997 = 19971998
)

// statDefs are the stats a condition may name.
var statDefs = map[string]statDef{
	"goals":           {RoleSkater, "s.goals", statsFrom1917, 1},
	"assists":         {RoleSkater, "s.assists", statsFrom1917, 2},
	"points":          {RoleSkater, "s.points", statsFrom1917, 3},
	"penalty_minutes": {RoleSkater, "s.penalty_minutes", statsFrom1917, 4},
	"plus_minus":      {RoleSkater, "s.plus_minus", statsFrom1959, 5},
	"shots_on_goal":   {RoleSkater, "s.shots_on_goal", statsFrom1959, 6},
	"toi_seconds":     {RoleSkater, "s.toi_seconds", statsFrom1997, 7},
	"hits":            {RoleSkater, "s.hits", statsFrom1997, 8},
	"blocked_shots":   {RoleSkater, "s.blocked_shots", statsFrom1997, 9},
	"giveaways":       {RoleSkater, "s.giveaways", statsFrom1997, 10},
	"takeaways":       {RoleSkater, "s.takeaways", statsFrom1997, 11},
	"saves":           {RoleGoalie, "s.saves", statsFrom1955, 1},
	"shots_against":   {RoleGoalie, "s.shots_against", statsFrom1955, 2},
	"goals_against":   {RoleGoalie, "s.goals_against", statsFrom1917, 3},
	"shutout":         {RoleGoalie, shutoutSQL, statsFrom1917, 4},
}

// StatNames lists the stats of a role in display order.
func StatNames(role Role) []string {
	var names []string
	for name, def := range statDefs {
		if def.role == role {
			names = append(names, name)
		}
	}
	sort.Slice(names, func(i, j int) bool { return statDefs[names[i]].displayOrder < statDefs[names[j]].displayOrder })
	return names
}

// Comparison is a condition's operator.
type Comparison string

const (
	// AtLeast: stat >= value.
	AtLeast Comparison = ">="
	// AtMost: stat <= value.
	AtMost Comparison = "<="
)

// StatCondition is one per-game condition on a box-score row.
type StatCondition struct {
	Stat  string
	Op    Comparison
	Value int
}

// GoalieDecisions are the decisions a goalie query may require.
var GoalieDecisions = []string{"W", "L", "T", "OTL"}

// StatLineQuery asks for the games whose box-score row meets every
// condition.
type StatLineQuery struct {
	Scope
	Conditions []StatCondition
	// Position (skaters only), TeamID, OpponentID and Outcome (the player's
	// team's result) filter the rows, conditions and denominator alike.
	Position   string
	TeamID     int64
	OpponentID int64
	Outcome    Result
	// Decision (goalies only) requires a goalie decision.
	Decision string
	// BeforeGameID, when set, keeps only games before that one (date, then
	// ID): the latest match is the "first since" answer.
	BeforeGameID int64
	Limit        int
}

// role is the role every condition names.
func (q StatLineQuery) role() Role {
	if q.Decision != "" {
		return RoleGoalie
	}
	return statDefs[q.Conditions[0].Stat].role
}

func (q StatLineQuery) normalize() (StatLineQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	if len(q.Conditions) == 0 || len(q.Conditions) > MaxStatConditions {
		return q, fmt.Errorf("%w: a stat line needs 1-%d conditions", ErrInvalidQuery, MaxStatConditions)
	}
	if err := q.validateConditions(); err != nil {
		return q, err
	}
	if err := q.validateFilters(); err != nil {
		return q, err
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// validateConditions refuses an unknown stat or operator, a value out of
// range, and conditions of two roles.
func (q StatLineQuery) validateConditions() error {
	var role Role
	for _, c := range q.Conditions {
		def, ok := statDefs[c.Stat]
		if !ok {
			return fmt.Errorf("%w: unknown stat %q (skater: %v; goalie: %v)", ErrInvalidQuery, c.Stat,
				StatNames(RoleSkater), StatNames(RoleGoalie))
		}
		if c.Op != AtLeast && c.Op != AtMost {
			return fmt.Errorf("%w: operator %q is not %q or %q", ErrInvalidQuery, c.Op, AtLeast, AtMost)
		}
		if c.Value < -maxStatValue || c.Value > maxStatValue {
			return fmt.Errorf("%w: value %d is outside ±%d", ErrInvalidQuery, c.Value, maxStatValue)
		}
		if role != "" && def.role != role {
			return fmt.Errorf("%w: skater and goalie stats cannot be combined", ErrInvalidQuery)
		}
		role = def.role
	}
	return nil
}

// validateFilters refuses a filter of the other role or an unknown value.
func (q StatLineQuery) validateFilters() error {
	role := statDefs[q.Conditions[0].Stat].role
	if q.Decision != "" {
		if role != RoleGoalie {
			return fmt.Errorf("%w: a decision applies to goalie stats only", ErrInvalidQuery)
		}
		if !contains(GoalieDecisions, q.Decision) {
			return fmt.Errorf("%w: decision %q is not one of %v", ErrInvalidQuery, q.Decision, GoalieDecisions)
		}
	}
	if q.Position != "" && role != RoleSkater {
		return fmt.Errorf("%w: a position applies to skater stats only", ErrInvalidQuery)
	}
	if err := validPosition(q.Position); err != nil {
		return err
	}
	switch q.Outcome {
	case "", ResultWin, ResultLoss, ResultTie:
		return nil
	default:
		return fmt.Errorf("%w: outcome %q is not win, loss or tie", ErrInvalidQuery, q.Outcome)
	}
}

func contains(values []string, v string) bool {
	for _, x := range values {
		if x == v {
			return true
		}
	}
	return false
}

// coveredFrom is the first season every condition's stat is recorded in.
func (q StatLineQuery) coveredFrom() int {
	from := 0
	for _, c := range q.Conditions {
		from = max(from, statDefs[c.Stat].coveredFrom)
	}
	return from
}

// StatLine is one matching game.
type StatLine struct {
	PlayerID   int64
	Name       string
	Position   string
	GameID     int64
	Date       time.Time
	Season     int
	TeamID     int64
	Team       string
	OpponentID int64
	Opponent   string
	Result     Result
	TeamScore  int
	OppScore   int
	// Decision is the goalie's decision; empty for skaters or none.
	Decision string
	// Stats holds every stat of the role for the row.
	Stats map[string]int
}

// StatLineAnswer lists the matches, the latest first.
type StatLineAnswer struct {
	Version string
	// Cutoff is the latest final game date of the searched seasons.
	Cutoff time.Time
	// SearchedSeasons is the season range searched (both 0 when no season
	// of the scope records every stat); UnsupportedSeasons the scope's
	// seasons left out because a stat was not recorded.
	SearchedFrom       int
	SearchedTo         int
	UnsupportedSeasons []int
	// EligibleRows is the denominator: the player-games of the searched
	// seasons passing the filters; Matches those meeting every condition.
	EligibleRows int
	Matches      int
	Rarity       float64
	Lines        []StatLine
	Page         Page
}

// searchRange splits the scope into the searched seasons and the
// unsupported ones.
func (q StatLineQuery) searchRange() (from, to int, unsupported []int) {
	covered := q.coveredFrom()
	for _, season := range q.Seasons() {
		if season < covered {
			unsupported = append(unsupported, season)
			continue
		}
		if from == 0 {
			from = season
		}
		to = season
	}
	return from, to, unsupported
}
