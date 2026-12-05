package usagealert

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagechange"
)

// breakComparisons are two change comparisons whose recent windows start
// after a regime break: an absence and a club change.
func breakComparisons() []usagechange.Comparison {
	absence := comparison(riser, usagechange.MetricTOIPerGame, usagechange.CategoryUsage, 5, day(20))
	absence.Break = &usagechange.Break{
		Kind: usagechange.BreakAbsence, FirstGameID: 12, FirstGameDate: day(12), MissedGames: 5,
		FromTeamID: homeClub, ToTeamID: homeClub,
	}
	trade := comparison(steady, usagechange.MetricPowerPlayShare, usagechange.CategoryUsage, 4, day(20))
	trade.Break = &usagechange.Break{
		Kind: usagechange.BreakClubChange, FirstGameID: 14, FirstGameDate: day(14),
		FromTeamID: awayClub, ToTeamID: homeClub,
	}
	for _, c := range []*usagechange.Comparison{&absence, &trade} {
		c.Evidence = []usagechange.EvidenceGame{
			{GameID: 20, Date: day(20), TeamID: homeClub, Numerator: 1, Denominator: 2, Value: 0.5, Supports: true},
		}
	}
	return []usagechange.Comparison{absence, trade}
}

func TestBreakJSON_RoundTripsBothKinds(t *testing.T) {
	for _, c := range breakComparisons() {
		data, err := json.Marshal(toBreakJSON(c.Break))
		require.NoError(t, err)
		var decoded *breakJSON
		require.NoError(t, json.Unmarshal(data, &decoded))
		got, err := decoded.regimeBreak()
		require.NoError(t, err)
		assert.Equal(t, c.Break, got)
	}
}

func TestBreakJSON_NoBreakIsNull(t *testing.T) {
	assert.Nil(t, toBreakJSON(nil))
	got, err := (*breakJSON)(nil).regimeBreak()
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestBreakJSON_RefusesAMalformedDate(t *testing.T) {
	_, err := (&breakJSON{Kind: usagechange.BreakAbsence, FirstGameDate: "2026-13-01"}).regimeBreak()
	require.ErrorContains(t, err, `parse date "2026-13-01"`)
}
