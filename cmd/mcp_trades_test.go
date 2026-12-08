package cmd

import (
	"context"
	"testing"
	"time"

	"github.com/sperano/nhl-api-go/nhl"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/tradecompare"
)

func TestNewTradeComparerReadsSchedulesOnlyWithADataPath(t *testing.T) {
	withoutPath := newTradeComparer(nil, nil, "").Source.(*tradecompare.PGSource)
	assert.Nil(t, withoutPath.Schedules, "no data path: the games of imported days only")

	const season, club = 2026, "TOR"
	dataPath := t.TempDir()
	game := `{"games":[{"id":2026020001,"gameType":2,"gameDate":"2026-12-10","startTimeUTC":"2026-12-11T00:00:00Z",` +
		`"gameState":"FUT","homeTeam":{"id":10},"awayTeam":{"id":8}}]}`
	res := resource.ClubScheduleSeason{Season: nhl.NewSeason(season), TeamAbbrev: club}
	require.NoError(t, resource.Write(context.Background(), store.NewFSStorage(dataPath), res, []byte(game)))

	withPath := newTradeComparer(nil, nil, dataPath).Source.(*tradecompare.PGSource)
	require.NotNil(t, withPath.Schedules)
	schedule, err := withPath.Schedules.ClubSchedule(context.Background(), season, club)

	require.NoError(t, err, "the schedules are read under the data path")
	assert.Equal(t, []planner.ScheduledGame{{ID: 2026020001, HomeTeamID: 10, AwayTeamID: 8,
		Date: time.Date(2026, 12, 10, 0, 0, 0, 0, time.UTC), Start: time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC), Playable: true}},
		schedule.Games)
}
