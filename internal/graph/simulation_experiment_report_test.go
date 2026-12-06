package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/simreport"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSimReporter records its call and returns rep or err.
type fakeSimReporter struct {
	rep     simreport.Report
	err     error
	calls   int
	batchID int32
	reg     *time.Time
}

func (f *fakeSimReporter) Report(_ context.Context, batchID int32, reg *time.Time) (simreport.Report, error) {
	f.calls++
	f.batchID, f.reg = batchID, reg
	return f.rep, f.err
}

func TestSimExperimentReportRendersMarkdownAndJSON(t *testing.T) {
	t.Parallel()
	rep := simreport.Report{Version: simreport.ReportVersion, Batch: simreport.BatchSummary{ID: 4, Name: "lab"},
		Leakage: simreport.Leakage{Retrospective: true, Statement: "Retrospective replay."}}
	fake := &fakeSimReporter{rep: rep}
	r := &Resolver{SimReports: fake}
	reg := " 2026-01-02T03:04:05Z "
	got, err := r.simExperimentReportImpl(context.Background(), 4, &reg)
	require.NoError(t, err)
	assert.Equal(t, int32(4), fake.batchID)
	require.NotNil(t, fake.reg)
	assert.Equal(t, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), *fake.reg)
	assert.Equal(t, 4, got.BatchID)
	assert.Equal(t, simreport.ReportVersion, got.Version)
	assert.True(t, got.Retrospective)
	assert.Contains(t, got.Markdown, "# Strategy lab report: batch 4 \"lab\"\n")
	assert.Contains(t, got.Markdown, "## Historical memory leakage\n\nRetrospective replay.\n")
	var decoded simreport.Report
	require.NoError(t, json.Unmarshal([]byte(got.JSON), &decoded))
	assert.Equal(t, "lab", decoded.Batch.Name)
	assert.True(t, decoded.Leakage.Retrospective)
}

func TestSimExperimentReportWithoutRegistrationPassesNil(t *testing.T) {
	t.Parallel()
	fake := &fakeSimReporter{}
	_, err := (&Resolver{SimReports: fake}).simExperimentReportImpl(context.Background(), 1, nil)
	require.NoError(t, err)
	assert.Nil(t, fake.reg)
}

func TestSimExperimentReportAbsentBatches(t *testing.T) {
	t.Parallel()
	fake := &fakeSimReporter{err: fmt.Errorf("%w: 9", simreport.ErrBatchNotFound)}
	r := &Resolver{SimReports: fake}
	got, err := r.simExperimentReportImpl(context.Background(), 9, nil)
	require.NoError(t, err)
	assert.Nil(t, got)

	for _, id := range []int{0, -1, 1 << 31} {
		got, err = r.simExperimentReportImpl(context.Background(), id, nil)
		require.NoError(t, err)
		assert.Nil(t, got, "id %d", id)
	}
	assert.Equal(t, 1, fake.calls, "an out-of-range id never reaches the store")
}

func TestSimExperimentReportErrors(t *testing.T) {
	t.Parallel()
	_, err := (&Resolver{}).simExperimentReportImpl(context.Background(), 1, nil)
	assert.ErrorIs(t, err, errDatabaseNotConfigured)

	fake := &fakeSimReporter{}
	bad := "2026-01-02"
	_, err = (&Resolver{SimReports: fake}).simExperimentReportImpl(context.Background(), 1, &bad)
	assert.ErrorIs(t, err, ErrInvalidRegisteredAt)
	assert.EqualError(t, err, `registeredAt must be an RFC 3339 time: "2026-01-02"`)
	assert.Equal(t, 0, fake.calls)

	boom := errors.New("boom")
	_, err = (&Resolver{SimReports: &fakeSimReporter{err: boom}}).simExperimentReportImpl(context.Background(), 3, nil)
	assert.ErrorIs(t, err, boom)
	assert.EqualError(t, err, "report sim experiment batch 3: boom")
}
