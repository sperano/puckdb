package curiosity

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestScopeValidate(t *testing.T) {
	assert.NoError(t, Scope{GameType: Playoffs, FromSeason: 19171918, ToSeason: fixSeason}.Validate())
	for name, s := range map[string]Scope{
		"game type":   {GameType: "all_star", FromSeason: fixSeason, ToSeason: fixSeason},
		"end year":    {GameType: RegularSeason, FromSeason: 20232025, ToSeason: fixSeason},
		"before 1917": {GameType: RegularSeason, FromSeason: 19161917, ToSeason: fixSeason},
		"reversed":    {GameType: RegularSeason, FromSeason: fixSeason, ToSeason: fixPrevSeason},
		"zero":        {GameType: RegularSeason},
	} {
		assert.ErrorIs(t, s.Validate(), ErrInvalidQuery, name)
	}
}

func TestScopeSeasons(t *testing.T) {
	assert.Equal(t, []int{20212022, 20222023, 20232024},
		Scope{GameType: RegularSeason, FromSeason: 20212022, ToSeason: fixSeason}.Seasons())
}

func TestCurrentSeasonRollsOverInJuly(t *testing.T) {
	assert.Equal(t, 20252026, CurrentSeason(time.Date(2026, time.June, 30, 0, 0, 0, 0, time.UTC)))
	assert.Equal(t, 20262027, CurrentSeason(time.Date(2026, time.July, 1, 0, 0, 0, 0, time.UTC)))
}

func TestNormalizeLimit(t *testing.T) {
	limit, err := normalizeLimit(0)
	assert.NoError(t, err)
	assert.Equal(t, DefaultLimit, limit)
	limit, err = normalizeLimit(MaxLimit)
	assert.NoError(t, err)
	assert.Equal(t, MaxLimit, limit)
	_, err = normalizeLimit(MaxLimit + 1)
	assert.ErrorIs(t, err, ErrInvalidQuery)
}

func TestCompetitionRanksAndCut(t *testing.T) {
	values := []int{9, 7, 7, 7, 5}
	ranks := competitionRanks(len(values), func(i, j int) bool { return values[i] == values[j] })
	assert.Equal(t, []int{1, 2, 2, 2, 5}, ranks)

	n, page := cut(ranks, 2)
	assert.Equal(t, 2, n)
	assert.Equal(t, Page{Total: 5, MoreAtLastRank: 2}, page, "two more share rank 2")

	n, page = cut(ranks, 4)
	assert.Equal(t, 4, n)
	assert.Equal(t, Page{Total: 5}, page, "the cut falls between ranks")

	n, page = cut(ranks, 10)
	assert.Equal(t, 5, n)
	assert.Equal(t, Page{Total: 5}, page)
}

func TestEarnsPoint(t *testing.T) {
	for _, c := range []struct {
		gameType GameType
		season   int
		result   Result
		decision Decision
		want     bool
	}{
		{RegularSeason, fixOldSeason, ResultWin, DecisionRegulation, true},
		{RegularSeason, fixOldSeason, ResultTie, DecisionOvertime, true},
		{RegularSeason, 19981999, ResultLoss, DecisionOvertime, false},
		{RegularSeason, FirstOvertimeLossPointSeason, ResultLoss, DecisionOvertime, true},
		{RegularSeason, fixSeason, ResultLoss, DecisionShootout, true},
		{RegularSeason, fixSeason, ResultLoss, DecisionRegulation, false},
		{Playoffs, fixSeason, ResultLoss, DecisionOvertime, false},
	} {
		assert.Equal(t, c.want, earnsPoint(c.gameType, c.season, c.result, c.decision), "%+v", c)
	}
}

func TestParseClock(t *testing.T) {
	secs, err := parseClock("19:59")
	assert.NoError(t, err)
	assert.Equal(t, 19*60+59, secs)
	for _, bad := range []string{"", "1:00", "01:60", "aa:00", "01:0a", "-1:00", "0100", "+5:00", "01:+5", "-5:00"} {
		_, err := parseClock(bad)
		assert.Error(t, err, bad)
	}
	assert.Equal(t, "05:07", formatClock(5*60+7))
}
