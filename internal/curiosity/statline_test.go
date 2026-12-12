package curiosity

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStatLineQueryValidation(t *testing.T) {
	goals := []StatCondition{{Stat: "goals", Op: AtLeast, Value: 3}}
	for name, q := range map[string]StatLineQuery{
		"no condition":     {},
		"too many":         {Conditions: append(append(append(append([]StatCondition{}, goals...), goals...), goals...), append(goals, goals...)...)},
		"unknown stat":     {Conditions: []StatCondition{{Stat: "fights", Op: AtLeast, Value: 1}}},
		"unknown operator": {Conditions: []StatCondition{{Stat: "goals", Op: "=", Value: 1}}},
		"value too large":  {Conditions: []StatCondition{{Stat: "goals", Op: AtLeast, Value: maxStatValue + 1}}},
		"mixed roles": {Conditions: []StatCondition{
			{Stat: "goals", Op: AtLeast, Value: 1}, {Stat: "saves", Op: AtLeast, Value: 1},
		}},
		"skater decision":  {Conditions: goals, Decision: "W"},
		"unknown decision": {Conditions: []StatCondition{{Stat: "saves", Op: AtLeast, Value: 1}}, Decision: "X"},
		"goalie position":  {Conditions: []StatCondition{{Stat: "saves", Op: AtLeast, Value: 1}}, Position: "D"},
		"unknown position": {Conditions: goals, Position: "W"},
		"unknown outcome":  {Conditions: goals, Outcome: "draw"},
		"limit below zero": {Conditions: goals, Limit: -1},
		"reversed seasons": {Conditions: goals, Scope: Scope{GameType: RegularSeason, FromSeason: fixSeason, ToSeason: fixPrevSeason}},
		"malformed season": {Conditions: goals, Scope: Scope{GameType: RegularSeason, FromSeason: 20232025, ToSeason: fixSeason}},
	} {
		t.Run(name, func(t *testing.T) {
			if q.Scope == (Scope{}) {
				q.Scope = scope2324()
			}
			_, err := q.normalize()
			assert.ErrorIs(t, err, ErrInvalidQuery)
		})
	}
}

func TestStatLineSearchRangeLeavesOutUnrecordedSeasons(t *testing.T) {
	q := StatLineQuery{
		Scope:      Scope{GameType: RegularSeason, FromSeason: 19571958, ToSeason: 19611962},
		Conditions: []StatCondition{{Stat: "goals", Op: AtLeast, Value: 1}, {Stat: "shots_on_goal", Op: AtLeast, Value: 5}},
	}

	from, to, unsupported := q.searchRange()

	assert.Equal(t, 19591960, from)
	assert.Equal(t, 19611962, to)
	assert.Equal(t, []int{19571958, 19581959}, unsupported)
}

func TestStatNamesInDisplayOrder(t *testing.T) {
	require.Equal(t, []string{"saves", "shots_against", "goals_against", "shutout"}, StatNames(RoleGoalie))
	assert.Equal(t, "goals", StatNames(RoleSkater)[0])
}
