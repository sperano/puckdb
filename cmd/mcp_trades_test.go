package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/tradecompare"
)

func TestNewTradeComparerReadsSchedulesOnlyWithADataPath(t *testing.T) {
	withoutPath := newTradeComparer(nil, nil, "").Source.(*tradecompare.PGSource)
	assert.Nil(t, withoutPath.Schedules, "no data path: the games of imported days only")

	withPath := newTradeComparer(nil, nil, t.TempDir()).Source.(*tradecompare.PGSource)
	require.NotNil(t, withPath.Schedules)
	assert.IsType(t, planner.CachedSchedules{}, withPath.Schedules)
}
