package tradeeval

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
)

// fxOpenSeatTrade is A sending C 1 and LW 2 for B's C 21 (B dropping 26):
// A has one open seat and no LW, B none.
func fxOpenSeatTrade(t *testing.T, candidates map[int]string) (planner.Constraints, trade.Scenario, []planner.Game) {
	t.Helper()
	c, rules := fxConstraints(t, nil)
	in := fxTradeInput([]int{1, 2}, []int{21})
	in.Sides[1].Drops = []int{26}
	for id := 100; id < 100+len(candidates)+fxCandidateSpan; id++ {
		position, ok := candidates[id]
		if !ok {
			continue
		}
		in.Replacements = append(in.Replacements, planner.Candidate{Player: fxPlayer(id, "", position), AvailableFrom: fxDay(7)})
		in.Games = append(in.Games, fxGames(int64(id))...)
	}
	s := fxScenario(t, c, rules, in)
	require.Equal(t, 1, s.Teams[0].AddsAllowed)
	return c, s, in.Games
}

// fxCandidateSpan bounds the candidate IDs fxOpenSeatTrade looks for.
const fxCandidateSpan = 50

func TestEvaluateShortlistsSlotFillersBeyondTheBestAlone(t *testing.T) {
	candidates := map[int]string{}
	f := fxSkaters(newFxForecast(1))
	for id := 100; id < 100+ReplacementShortlist+1; id++ {
		candidates[id] = "C"
		f.set(id, projection.PlayerKindSkater, fxSkater(4, 0))
	}
	const filler = 140
	candidates[filler] = "LW"
	f.set(filler, projection.PlayerKindSkater, fxSkater(2, 0))
	c, s, games := fxOpenSeatTrade(t, candidates)

	a := fxEvaluate(t, c, s, games, f).Teams[0]

	assert.Equal(t, ReplacementShortlist+1, a.ReplacementsConsidered,
		"the best Cs alone, then the one LW filling the open slot")
	require.Len(t, a.Replacements, 1)
	assert.Equal(t, filler, a.Replacements[0].Player.YahooPlayerID,
		"2 goals a day at LW beat a C worth 1 a day more than 21 at C")
	assert.InDelta(t, 4.0, a.Replacements[0].ExpectedGain, fxEpsilon)
}

func TestEvaluateAddsNoReplacementThatAddsNothing(t *testing.T) {
	f := fxSkaters(newFxForecast(1)).set(100, projection.PlayerKindSkater, fxSkater(2, 0))
	c, s, games := fxOpenSeatTrade(t, map[int]string{100: "C"})

	a := fxEvaluate(t, c, s, games, f).Teams[0]

	assert.Equal(t, 1, a.ReplacementsConsidered)
	assert.Empty(t, a.Replacements, "a C worth 2 a day sits behind 21 (3), and no LW is offered")
}
