package graph

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeExperimentRunsRejectsAMalformedCost(t *testing.T) {
	t.Parallel()
	_, err := decodeExperimentRuns(
		[]sqlcdb.SimExperimentRun{{ID: 1}},
		[]sqlcdb.ListSimExperimentAttemptsRow{{RunID: 1, Attempt: 2, PoolCostUsd: pgtype.Numeric{NaN: true, Valid: true}}},
	)
	assert.ErrorContains(t, err, "decode attempt 2 of run 1 cost")
}

func TestDecodeExperimentBatchRejectsMalformedAmounts(t *testing.T) {
	t.Parallel()
	_, err := decodeExperimentBatch(sqlcdb.SimExperimentBatch{ID: 3, MaxCostUsd: pgtype.Numeric{NaN: true, Valid: true}}, pgtype.Numeric{})
	assert.ErrorContains(t, err, "decode sim experiment batch 3 amounts")
}

func TestExperimentTimestamps(t *testing.T) {
	t.Parallel()
	at := pgtype.Timestamptz{Time: time.Date(2026, 12, 6, 5, 4, 3, 0, time.FixedZone("EST", -5*3600)), Valid: true}
	assert.Equal(t, "2026-12-06T10:04:03Z", formatTimestamp(at))
	assert.Empty(t, formatTimestamp(pgtype.Timestamptz{}))
	require.NotNil(t, optionalTimestamp(at))
	assert.Equal(t, "2026-12-06T10:04:03Z", *optionalTimestamp(at))
	assert.Nil(t, optionalTimestamp(pgtype.Timestamptz{}))
}
