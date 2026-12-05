package usagealert

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/usagechange"
)

func TestReadRequestNormalize_RefusesInvalidRequests(t *testing.T) {
	tooMany := make([]int64, MaxReadPlayers+1)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	for name, tc := range map[string]struct {
		req  ReadRequest
		want string
	}{
		"no season":        {ReadRequest{PlayerIDs: []int64{1}, Today: day(1)}, "a season is required"},
		"no today":         {ReadRequest{Season: testSeason, PlayerIDs: []int64{1}}, "today's date is required"},
		"unknown category": {ReadRequest{Season: testSeason, PlayerIDs: []int64{1}, Today: day(1), Category: "luck"}, `unknown category "luck"`},
		"both selectors":   {ReadRequest{Season: testSeason, PlayerIDs: []int64{1}, TeamID: homeClub, Today: day(1)}, "players or a team, not both"},
		"negative team":    {ReadRequest{Season: testSeason, TeamID: -1, Today: day(1)}, "team -1"},
		"no selector":      {ReadRequest{Season: testSeason, Today: day(1)}, "0 players, want 1 to 50 (or a team)"},
		"too many players": {ReadRequest{Season: testSeason, PlayerIDs: tooMany, Today: day(1)}, "51 players, want 1 to 50"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := tc.req.normalize()
			require.ErrorIs(t, err, ErrInvalidRead)
			assert.ErrorContains(t, err, tc.want)
		})
	}
}

func TestReadRequestNormalize_DedupesPlayersAndTruncatesToday(t *testing.T) {
	ids := make([]int64, 0, MaxReadPlayers+1)
	for i := range MaxReadPlayers {
		ids = append(ids, int64(MaxReadPlayers-i))
	}
	ids = append(ids, 1) // a repeat counts once

	got, err := ReadRequest{Season: testSeason, PlayerIDs: ids, Today: day(3).Add(15 * time.Hour)}.normalize()

	require.NoError(t, err)
	assert.Len(t, got.PlayerIDs, MaxReadPlayers)
	assert.Equal(t, int64(1), got.PlayerIDs[0])
	assert.Equal(t, day(3), got.Today)
}

func TestSelectAlerts_KeepsTheFirstMaxReadAlertsInRankOrder(t *testing.T) {
	const extra = 3
	var r ReadResult
	for i := range MaxReadAlerts + extra {
		r.Snapshot.Alerts = append(r.Snapshot.Alerts, Alert{Rank: i + 1, ExpiresOn: day(20),
			Comparison: usagechange.Comparison{Category: usagechange.CategoryUsage}})
	}
	r.Snapshot.Alerts = append(r.Snapshot.Alerts,
		Alert{Rank: MaxReadAlerts + extra + 1, ExpiresOn: day(1), Comparison: usagechange.Comparison{Category: usagechange.CategoryUsage}},
		Alert{Rank: MaxReadAlerts + extra + 2, ExpiresOn: day(20), Comparison: usagechange.Comparison{Category: usagechange.CategoryProduction}})

	r.selectAlerts(ReadRequest{Today: day(10), Category: usagechange.CategoryUsage})

	require.Len(t, r.Snapshot.Alerts, MaxReadAlerts)
	assert.Equal(t, MaxReadAlerts, r.Snapshot.Alerts[MaxReadAlerts-1].Rank)
	assert.Equal(t, extra, r.TruncatedAlerts)
	assert.Equal(t, 1, r.ExpiredAlerts, "the expired alert is counted as expired, the production one not at all")
}
