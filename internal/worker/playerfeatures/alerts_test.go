package playerfeatures

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/usagealert"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
)

// fakeAlertRefresher records its calls and returns result, err.
type fakeAlertRefresher struct {
	seasons []int
	todays  []time.Time
	result  usagealert.RefreshResult
	err     error
}

func (f *fakeAlertRefresher) Refresh(_ context.Context, season int, today time.Time) (usagealert.RefreshResult, error) {
	f.seasons = append(f.seasons, season)
	f.todays = append(f.todays, today)
	return f.result, f.err
}

func runAlertRefresh(t *testing.T, a *Activities) (AlertRefreshResult, error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(a.RefreshUsageAlerts)
	future, err := env.ExecuteActivity(a.RefreshUsageAlerts, RefreshInput{Season: testSeason})
	if err != nil {
		return AlertRefreshResult{}, err
	}
	var result AlertRefreshResult
	require.NoError(t, future.Get(&result))
	return result, nil
}

func TestRefreshUsageAlertsReportsTheSnapshot(t *testing.T) {
	cutoff := time.Date(2026, time.December, 4, 0, 0, 0, 0, time.UTC)
	alerts := &fakeAlertRefresher{result: usagealert.RefreshResult{
		Outcome: playerfeature.RefreshReused,
		Snapshot: usagealert.Snapshot{ID: "alerts-1", Set: usagealert.Set{
			Cutoff: cutoff, InputRevision: 9, Alerts: []usagealert.Alert{{Rank: 1}, {Rank: 2}},
		}},
	}}
	tokyo := time.FixedZone("JST", 9*60*60)
	now := time.Date(2026, time.December, 5, 8, 0, 0, 0, tokyo)

	got, err := runAlertRefresh(t, &Activities{Alerts: alerts, Now: func() time.Time { return now }})

	require.NoError(t, err)
	assert.Equal(t, AlertRefreshResult{
		Outcome: playerfeature.RefreshReused, SnapshotID: "alerts-1", Cutoff: "2026-12-04", InputRevision: 9, Alerts: 2,
	}, got)
	assert.Equal(t, []int{testSeason}, alerts.seasons)
	assert.Equal(t, []time.Time{now.UTC()}, alerts.todays, "today is the UTC clock (still December 4)")
}

func TestRefreshUsageAlertsReportsASkippedSeason(t *testing.T) {
	alerts := &fakeAlertRefresher{result: usagealert.RefreshResult{Outcome: playerfeature.RefreshNoGames}}

	got, err := runAlertRefresh(t, &Activities{Alerts: alerts})

	require.NoError(t, err)
	assert.Equal(t, AlertRefreshResult{Outcome: playerfeature.RefreshNoGames}, got)
}

func TestRefreshUsageAlertsReturnsTheStoreError(t *testing.T) {
	alerts := &fakeAlertRefresher{err: errors.New("load failed")}

	_, err := runAlertRefresh(t, &Activities{Alerts: alerts})

	require.ErrorContains(t, err, "load failed")
}
