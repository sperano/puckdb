package cmd

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testMonitorConfig shrinks the polling knobs so monitor loops run in
// milliseconds instead of the production seconds.
func testMonitorConfig() monitorConfig {
	return monitorConfig{
		startupDelay: 0,
		pollInterval: time.Millisecond,
		maxBackoff:   4 * time.Millisecond,
		maxFailures:  3,
	}
}

// monitorTestTimeout bounds every monitor-loop test. The loop-termination
// tests are regression tests for former infinite-poll bugs; without a
// deadline, a reintroduced bug would wedge the whole package until the go
// test timeout instead of failing the right test in seconds.
const monitorTestTimeout = 10 * time.Second

func monitorTestContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), monitorTestTimeout)
	t.Cleanup(cancel)
	return ctx
}

// newTestView returns a slot of a sync board writing to io.Discard, closed
// at the end of the test.
func newTestView(t *testing.T) progressView {
	t.Helper()
	board := newSyncBoard(io.Discard)
	t.Cleanup(board.Close)
	return board.Slot(0)
}

func statusOf(s model.TemporalWorkflowStatus) *WorkflowStatus {
	return &WorkflowStatus{Result: &model.WorkflowResult{Status: s}}
}

// TestClassifyWorkflowStatus_CoversEveryStatus checks the classification of
// every TemporalWorkflowStatus value. Iterating AllTemporalWorkflowStatus
// makes the test fail when a new status is added to the schema without an
// explicit classification decision here.
func TestClassifyWorkflowStatus_CoversEveryStatus(t *testing.T) {
	t.Parallel()

	type expectation struct {
		terminal bool
		errText  string // "" means no error expected
	}
	expectations := map[model.TemporalWorkflowStatus]expectation{
		model.TemporalWorkflowStatusUnspecified:    {terminal: false},
		model.TemporalWorkflowStatusRunning:        {terminal: false},
		model.TemporalWorkflowStatusContinuedAsNew: {terminal: false},
		model.TemporalWorkflowStatusCompleted:      {terminal: true},
		model.TemporalWorkflowStatusFailed:         {terminal: true, errText: "workflow failed"},
		model.TemporalWorkflowStatusCanceled:       {terminal: true, errText: "workflow was canceled"},
		model.TemporalWorkflowStatusTerminated:     {terminal: true, errText: "workflow was terminated"},
		model.TemporalWorkflowStatusTimedOut:       {terminal: true, errText: "workflow timed out"},
	}

	for _, status := range model.AllTemporalWorkflowStatus {
		exp, ok := expectations[status]
		require.Truef(t, ok,
			"no expectation for status %s — classify it in classifyWorkflowStatus and add it here", status)

		terminal, err := classifyWorkflowStatus(statusOf(status))
		assert.Equalf(t, exp.terminal, terminal, "status %s: terminal", status)
		if exp.errText == "" {
			assert.NoErrorf(t, err, "status %s", status)
		} else {
			assert.ErrorContainsf(t, err, exp.errText, "status %s", status)
		}
	}
}

// TestClassifyWorkflowStatus_FailedIncludesReason verifies the failure reason
// is carried into the error when the workflow reports one.
func TestClassifyWorkflowStatus_FailedIncludesReason(t *testing.T) {
	t.Parallel()

	reason := "activity exploded"
	status := statusOf(model.TemporalWorkflowStatusFailed)
	status.Result.FailureReason = &reason

	terminal, err := classifyWorkflowStatus(status)
	assert.True(t, terminal)
	assert.ErrorContains(t, err, "activity exploded")
}

// sequencedFetcher returns each status in order, repeating the last one once
// the sequence is exhausted. Calls happen on the monitor goroutine only, so
// plain fields are safe.
type sequencedFetcher struct {
	calls    int
	sequence []func() (*WorkflowStatus, error)
}

func (f *sequencedFetcher) fetch(_ context.Context) (*WorkflowStatus, error) {
	idx := f.calls
	if idx >= len(f.sequence) {
		idx = len(f.sequence) - 1
	}
	f.calls++
	return f.sequence[idx]()
}

func succeedWith(s model.TemporalWorkflowStatus) func() (*WorkflowStatus, error) {
	return func() (*WorkflowStatus, error) { return statusOf(s), nil }
}

func failWith(err error) func() (*WorkflowStatus, error) {
	return func() (*WorkflowStatus, error) { return nil, err }
}

// TestMonitorWorkflow_TerminalStates verifies the single-workflow monitor
// shares the classification: success on COMPLETED, error otherwise.
func TestMonitorWorkflow_TerminalStates(t *testing.T) {
	t.Parallel()

	t.Run("completed", func(t *testing.T) {
		t.Parallel()
		fetcher := &sequencedFetcher{sequence: []func() (*WorkflowStatus, error){
			succeedWith(model.TemporalWorkflowStatusRunning),
			succeedWith(model.TemporalWorkflowStatusCompleted),
		}}
		err := testMonitorConfig().monitorWorkflow(monitorTestContext(t), newTestView(t), fetcher.fetch, workflowInitialize)
		require.NoError(t, err)
		assert.Equal(t, 2, fetcher.calls)
	})

	t.Run("timed out", func(t *testing.T) {
		t.Parallel()
		fetcher := &sequencedFetcher{sequence: []func() (*WorkflowStatus, error){
			succeedWith(model.TemporalWorkflowStatusTimedOut),
		}}
		err := testMonitorConfig().monitorWorkflow(monitorTestContext(t), newTestView(t), fetcher.fetch, workflowInitialize)
		assert.ErrorContains(t, err, "workflow timed out")
	})
}

// TestMonitorWorkflow_FailureLimit verifies the single-workflow monitor stops
// after maxFailures consecutive query errors.
func TestMonitorWorkflow_FailureLimit(t *testing.T) {
	t.Parallel()

	apiDown := errors.New("api down")
	fetcher := &sequencedFetcher{sequence: []func() (*WorkflowStatus, error){
		failWith(apiDown),
	}}
	cfg := testMonitorConfig()

	err := cfg.monitorWorkflow(monitorTestContext(t), newTestView(t), fetcher.fetch, workflowInitialize)

	require.Error(t, err)
	assert.ErrorIs(t, err, apiDown)
	assert.ErrorContains(t, err, "3 times consecutively")
	assert.Equal(t, cfg.maxFailures, fetcher.calls)
}

// TestMonitorWorkflow_SuccessResetsTheFailureCounter checks a successful
// query resets the consecutive failures: four failures in all, never three
// in a row, stay under the limit of three.
func TestMonitorWorkflow_SuccessResetsTheFailureCounter(t *testing.T) {
	t.Parallel()

	apiDown := errors.New("api down")
	fetcher := &sequencedFetcher{sequence: []func() (*WorkflowStatus, error){
		failWith(apiDown),
		failWith(apiDown),
		succeedWith(model.TemporalWorkflowStatusRunning),
		failWith(apiDown),
		failWith(apiDown),
		succeedWith(model.TemporalWorkflowStatusCompleted),
	}}

	err := testMonitorConfig().monitorWorkflow(monitorTestContext(t), newTestView(t), fetcher.fetch, workflowInitialize)

	require.NoError(t, err)
	assert.Equal(t, 6, fetcher.calls)
}

// recordingView is a progressView recording the warnings SetStatus gets.
type recordingView struct {
	warnings []string
}

func (v *recordingView) SetStatus(_, warning string) { v.warnings = append(v.warnings, warning) }
func (v *recordingView) PrintAbove(fn func())        { fn() }
func (v *recordingView) Stop()                       {}
func (v *recordingView) Cancel()                     {}

// TestMonitorWorkflow_ShowsTheYahooTokenWarning checks the monitor passes the
// Yahoo token warning to its view while the token is missing, and none once
// it is present.
func TestMonitorWorkflow_ShowsTheYahooTokenWarning(t *testing.T) {
	t.Parallel()

	const loginURL = "https://puckdb.example/yahoo/login"
	missing := statusOf(model.TemporalWorkflowStatusRunning)
	missing.YahooTokenMissing = true
	missing.YahooLoginURL = loginURL
	fetcher := &sequencedFetcher{sequence: []func() (*WorkflowStatus, error){
		func() (*WorkflowStatus, error) { return missing, nil },
		succeedWith(model.TemporalWorkflowStatusCompleted),
	}}
	view := &recordingView{}

	err := testMonitorConfig().monitorWorkflow(monitorTestContext(t), view, fetcher.fetch, workflowInitialize)

	require.NoError(t, err)
	assert.Equal(t, []string{
		"\033[38;5;196m⚠ No Yahoo token — visit " + loginURL + "\033[0m",
		"",
	}, view.warnings)
}

// TestPollDelay verifies the exponential backoff on consecutive failures.
func TestPollDelay(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                string
		consecutiveFailures int
		want                time.Duration
	}{
		{"no failures returns base interval", 0, config.DefaultWorkflowPollInterval},
		{"first failure doubles interval", 1, config.DefaultWorkflowPollInterval * 2},
		{"second failure quadruples interval", 2, config.DefaultWorkflowPollInterval * 4},
		{"third failure 8x interval", 3, config.DefaultWorkflowPollInterval * 8},
		{"high failure count caps at max backoff", 10, config.MaxWorkflowPollBackoff},
		{"very high failure count still caps at max", 20, config.MaxWorkflowPollBackoff},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := defaultMonitorConfig().pollDelay(tt.consecutiveFailures)
			if got != tt.want {
				t.Errorf("pollDelay(%d) = %v, want %v", tt.consecutiveFailures, got, tt.want)
			}
		})
	}
}
