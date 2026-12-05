package cmd

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// graphHarness fakes the workflows of a sync graph: each trigger records
// its step's start, and each status is RUNNING until the test ends the step
// (or COMPLETED at once, with autoComplete).
type graphHarness struct {
	t            *testing.T
	autoComplete bool
	mu           sync.Mutex
	events       []string
	started      chan string
	outcomes     map[string]chan model.TemporalWorkflowStatus
}

// graphHarnessCapacity bounds the steps one harness fakes: the started
// channel holds every start, so a trigger never blocks.
const graphHarnessCapacity = 32

func newGraphHarness(t *testing.T) *graphHarness {
	return &graphHarness{
		t:        t,
		started:  make(chan string, graphHarnessCapacity),
		outcomes: map[string]chan model.TemporalWorkflowStatus{},
	}
}

func (h *graphHarness) record(event string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.events = append(h.events, event)
}

// fake replaces s's workflow with the harness's.
func (h *graphHarness) fake(s syncStep) syncStep {
	outcome := make(chan model.TemporalWorkflowStatus, 1)
	h.outcomes[s.name] = outcome
	name := s.name
	s.trigger = func() (bool, error) {
		h.record("start:" + name)
		h.started <- name
		return true, nil
	}
	s.getStatus = func(context.Context) (*WorkflowStatus, error) {
		if h.autoComplete {
			h.record("end:" + name)
			return statusOf(model.TemporalWorkflowStatusCompleted), nil
		}
		select {
		case status := <-outcome:
			h.record("end:" + name)
			return statusOf(status), nil
		default:
			return statusOf(model.TemporalWorkflowStatusRunning), nil
		}
	}
	return s
}

func (h *graphHarness) step(name string, wt workflowType, deps ...string) syncStep {
	return h.fake(syncStep{name: name, wt: wt, label: name + " step", deps: deps})
}

func (h *graphHarness) end(name string, status model.TemporalWorkflowStatus) {
	h.outcomes[name] <- status
}

// waitStarted waits until every step of names started, failing the test on
// the monitor test timeout.
func (h *graphHarness) waitStarted(ctx context.Context, names ...string) {
	h.t.Helper()
	pending := slices.Clone(names)
	for len(pending) > 0 {
		select {
		case name := <-h.started:
			pending = slices.DeleteFunc(pending, func(n string) bool { return n == name })
		case <-ctx.Done():
			h.t.Fatalf("steps %v never started", pending)
		}
	}
}

func (h *graphHarness) eventLog() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.events)
}

// assertBefore checks first happened, and before second.
func assertBefore(t *testing.T, events []string, first, second string) {
	t.Helper()
	i, j := slices.Index(events, first), slices.Index(events, second)
	require.NotEqual(t, -1, i, "%s never happened in %v", first, events)
	require.NotEqual(t, -1, j, "%s never happened in %v", second, events)
	assert.Less(t, i, j, "%s must come before %s in %v", first, second, events)
}

// runGraph runs runSyncGraph in the background and returns its error
// channel.
func runGraph(ctx context.Context, out io.Writer, steps []syncStep, enabled map[string]bool) <-chan error {
	errc := make(chan error, 1)
	go func() {
		errc <- runSyncGraph(ctx, out, &syncState{}, steps, enabled, testMonitorConfig())
	}()
	return errc
}

func enable(names ...string) map[string]bool {
	enabled := map[string]bool{}
	for _, name := range names {
		enabled[name] = true
	}
	return enabled
}

// Independent steps run at once (b starts while a runs) and a dependent
// starts only once its prerequisite ended.
func TestRunSyncGraph_IndependentStepsOverlapDependentsWait(t *testing.T) {
	ctx := monitorTestContext(t)
	h := newGraphHarness(t)
	steps := []syncStep{
		h.step("a", workflowInitialize),
		h.step("b", workflowYahooPlayers),
		h.step("c", workflowFetchSeasons, "a"),
	}
	errc := runGraph(ctx, io.Discard, steps, enable("a", "b", "c"))

	h.waitStarted(ctx, "a", "b")
	h.end("a", model.TemporalWorkflowStatusCompleted)
	h.waitStarted(ctx, "c")
	h.end("c", model.TemporalWorkflowStatusCompleted)
	h.end("b", model.TemporalWorkflowStatusCompleted)

	require.NoError(t, <-errc)
	events := h.eventLog()
	assertBefore(t, events, "end:a", "start:c")
	assertBefore(t, events, "start:b", "end:a")
}

// A failed step skips every step depending on it, directly or not, while an
// independent step still runs to success; the error names both.
func TestRunSyncGraph_FailureSkipsOnlyItsDependents(t *testing.T) {
	ctx := monitorTestContext(t)
	h := newGraphHarness(t)
	steps := []syncStep{
		h.step("a", workflowInitialize),
		h.step("b", workflowYahooPlayers, "a"),
		h.step("c", workflowFetchSeasons, "b"),
		h.step("d", workflowRefreshNews),
	}
	var out bytes.Buffer
	errc := runGraph(ctx, &out, steps, enable("a", "b", "c", "d"))

	h.waitStarted(ctx, "a", "d")
	h.end("a", model.TemporalWorkflowStatusFailed)
	h.end("d", model.TemporalWorkflowStatusCompleted)

	require.EqualError(t, <-errc, "a step failed: workflow failed\nskipped after a failed prerequisite: b, c")
	events := h.eventLog()
	assert.Contains(t, events, "end:d")
	assert.NotContains(t, events, "start:b")
	assert.NotContains(t, events, "start:c")
	assert.Contains(t, out.String(), "✗ a step failed: workflow failed\n")
	assert.Contains(t, out.String(), "- b step skipped: a step did not succeed\n")
	assert.Contains(t, out.String(), "- c step skipped: b step did not succeed\n")
}

// A disabled step never starts and does not block: its dependent waits for
// the disabled step's own prerequisites, here a for c, and none for e.
func TestRunSyncGraph_DisabledStepsPassOnTheirPrerequisites(t *testing.T) {
	ctx := monitorTestContext(t)
	h := newGraphHarness(t)
	steps := []syncStep{
		h.step("a", workflowInitialize),
		h.step("b", workflowYahooPlayers, "a"),
		h.step("c", workflowFetchSeasons, "b"),
		h.step("d", workflowRefreshNews),
		h.step("e", workflowFetchEdgeStats, "d"),
	}
	errc := runGraph(ctx, io.Discard, steps, enable("a", "c", "e"))

	h.waitStarted(ctx, "a", "e")
	h.end("e", model.TemporalWorkflowStatusCompleted)
	h.end("a", model.TemporalWorkflowStatusCompleted)
	h.waitStarted(ctx, "c")
	h.end("c", model.TemporalWorkflowStatusCompleted)

	require.NoError(t, <-errc)
	events := h.eventLog()
	assertBefore(t, events, "end:a", "start:c")
	assert.NotContains(t, events, "start:b")
	assert.NotContains(t, events, "start:d")
}

func TestRunSyncGraph_NoEnabledStepShowsNothing(t *testing.T) {
	h := newGraphHarness(t)
	var out bytes.Buffer
	err := runSyncGraph(monitorTestContext(t), &out, &syncState{},
		[]syncStep{h.step("a", workflowInitialize)}, nil, testMonitorConfig())

	require.NoError(t, err)
	assert.Empty(t, out.String())
	assert.Empty(t, h.eventLog())
}

// The real graph with every step: each step starts only after every step it
// depends on ended, so import-seasons and import-player-logs never overlap.
func TestRunSyncGraph_EveryStepStartsAfterItsPrerequisites(t *testing.T) {
	h := newGraphHarness(t)
	h.autoComplete = true
	steps := testSyncSteps()
	for i := range steps {
		steps[i] = h.fake(steps[i])
	}

	require.NoError(t, <-runGraph(monitorTestContext(t), io.Discard, steps, allSyncStepsEnabled()))

	events := h.eventLog()
	for _, s := range steps {
		for _, dep := range s.deps {
			assertBefore(t, events, "end:"+dep, "start:"+s.name)
		}
	}
}

// cancelRecorder is a GraphQL API recording the bodies of the requests it
// answers, each a successful cancel mutation.
type cancelRecorder struct {
	mu     sync.Mutex
	bodies []string
}

func (r *cancelRecorder) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	r.mu.Lock()
	r.bodies = append(r.bodies, string(body))
	r.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"data":{"cancelInitialize":true,"cancelFetchSeasons":true,"cancelImportSeasons":true}}`))
}

func (r *cancelRecorder) requests() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var all bytes.Buffer
	for _, b := range r.bodies {
		all.WriteString(b)
	}
	return all.String()
}

// An interrupt cancels the workflows of every running step and starts no
// other step.
func TestExecuteSync_InterruptCancelsEveryRunningStep(t *testing.T) {
	captureLog(t)
	recorder := &cancelRecorder{}
	srv := httptest.NewServer(recorder)
	t.Cleanup(srv.Close)

	ctx := monitorTestContext(t)
	rootCtx, interrupt := context.WithCancel(ctx)
	h := newGraphHarness(t)
	steps := []syncStep{
		h.step("a", workflowInitialize),
		h.step("b", workflowFetchSeasons),
		h.step("c", workflowImportSeasons, "a"),
	}
	state := &syncState{client: NewGraphQLClient(srv.URL)}
	errc := make(chan error, 1)
	go func() {
		errc <- executeSync(rootCtx, io.Discard, state, func(context.Context) []syncStep { return steps },
			enable("a", "b", "c"), testMonitorConfig())
	}()

	h.waitStarted(ctx, "a", "b")
	interrupt()
	err := <-errc

	require.EqualError(t, err, "canceled, sync interrupted: a, b\nnot started, sync interrupted: c")
	requests := recorder.requests()
	assert.Contains(t, requests, "cancelInitialize")
	assert.Contains(t, requests, "cancelFetchSeasons")
	assert.NotContains(t, requests, "cancelImportSeasons")
	assert.NotContains(t, h.eventLog(), "start:c")
	assert.Empty(t, state.current)
}

// An interrupt while a step waits for a run of its workflow that this sync
// did not start leaves that run alone, and reports the step as not
// started: its own run never was.
func TestExecuteSync_InterruptLeavesAWaitedForRunAlone(t *testing.T) {
	captureLog(t)
	recorder := &cancelRecorder{}
	srv := httptest.NewServer(recorder)
	t.Cleanup(srv.Close)

	ctx := monitorTestContext(t)
	rootCtx, interrupt := context.WithCancel(ctx)
	waiting := make(chan struct{})
	var once sync.Once
	steps := []syncStep{{
		name: "a", wt: workflowInitialize, label: "a step",
		trigger: func() (bool, error) { return false, alreadyRunningError() },
		getStatus: func(context.Context) (*WorkflowStatus, error) {
			once.Do(func() { close(waiting) })
			return statusOf(model.TemporalWorkflowStatusRunning), nil
		},
	}}
	state := &syncState{client: NewGraphQLClient(srv.URL)}
	var out bytes.Buffer
	errc := make(chan error, 1)
	go func() {
		errc <- executeSync(rootCtx, &out, state, func(context.Context) []syncStep { return steps },
			enable("a"), testMonitorConfig())
	}()

	select {
	case <-waiting:
	case <-ctx.Done():
		t.Fatal("the step never waited for the other run")
	}
	interrupt()

	require.EqualError(t, <-errc, "not started, sync interrupted: a")
	assert.Contains(t, out.String(), "⊘ a step not started")
	assert.NotContains(t, out.String(), "canceled")
	assert.Empty(t, recorder.requests(), "no cancel mutation for a run this sync did not start")
}

// An interrupted step is printed as canceled, never as failed.
func TestExecuteSync_InterruptedStepIsPrintedCanceled(t *testing.T) {
	captureLog(t)
	srv := httptest.NewServer(&cancelRecorder{})
	t.Cleanup(srv.Close)

	ctx := monitorTestContext(t)
	rootCtx, interrupt := context.WithCancel(ctx)
	h := newGraphHarness(t)
	steps := []syncStep{h.step("a", workflowInitialize)}
	var out bytes.Buffer
	errc := make(chan error, 1)
	go func() {
		errc <- executeSync(rootCtx, &out, &syncState{client: NewGraphQLClient(srv.URL)},
			func(context.Context) []syncStep { return steps }, enable("a"), testMonitorConfig())
	}()

	h.waitStarted(ctx, "a")
	interrupt()

	require.EqualError(t, <-errc, "canceled, sync interrupted: a")
	assert.Contains(t, out.String(), "⊘ a step canceled")
	assert.NotContains(t, out.String(), "✗")
}
