package cmd

import (
	"testing"

	"github.com/sperano/puckdb/internal/planner"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewWeeklyPlannerReadsSchedulesOnlyWithADataPath(t *testing.T) {
	withoutPath := newWeeklyPlanner(nil, nil, nil, "")
	assert.Nil(t, withoutPath.Schedules, "no data path: the games of imported days only")

	withPath := newWeeklyPlanner(nil, nil, nil, t.TempDir())
	require.NotNil(t, withPath.Schedules)
	assert.IsType(t, planner.CachedSchedules{}, withPath.Schedules)
}
