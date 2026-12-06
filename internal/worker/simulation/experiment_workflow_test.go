package simulation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

const (
	// testPoolDuration is how long a fake pool runs (skipped time).
	testPoolDuration = time.Hour
	// testPoolIDOffset turns a run ID into its fake pool ID.
	testPoolIDOffset = 100
	// testBatchID is the batch every test runs.
	testBatchID = 9
)

// ExperimentWorkflowTestSuite drives SimExperimentBatchWorkflow with
// stubbed experiment activities and a fake SimPoolWorkflow child.
type ExperimentWorkflowTestSuite struct {
	suite.Suite
	testsuite.WorkflowTestSuite

	env  *testsuite.TestWorkflowEnvironment
	acts *ExperimentActivities

	// pool is the fake child's behaviour; it defaults to running
	// testPoolDuration and completing.
	pool func(ctx workflow.Context, in SimPoolWorkflowInput) error
	// poolWorkflowIDs records each child's workflow ID, in start order.
	poolWorkflowIDs []string
	// running and peak count the fake pools running at once.
	running, peak int

	started  []StartExperimentAttemptInput
	finished []FinishExperimentAttemptInput
	batch    []FinishExperimentBatchInput
	// cost is each attempt's spend by run ID.
	cost map[int32]float64
}

func TestExperimentWorkflowTestSuite(t *testing.T) {
	suite.Run(t, new(ExperimentWorkflowTestSuite))
}

func (s *ExperimentWorkflowTestSuite) SetupTest() {
	s.env = s.NewTestWorkflowEnvironment()
	s.acts = &ExperimentActivities{}
	for _, r := range experimentActivityRegistrations(s.acts) {
		s.env.RegisterActivityWithOptions(r.fn, activity.RegisterOptions{Name: r.name})
	}
	s.pool = func(ctx workflow.Context, _ SimPoolWorkflowInput) error {
		return workflow.Sleep(ctx, testPoolDuration)
	}
	s.env.RegisterWorkflowWithOptions(func(ctx workflow.Context, in SimPoolWorkflowInput) error {
		s.poolWorkflowIDs = append(s.poolWorkflowIDs, workflow.GetInfo(ctx).WorkflowExecution.ID)
		s.running++
		s.peak = max(s.peak, s.running)
		defer func() { s.running-- }()
		return s.pool(ctx, in)
	}, workflow.RegisterOptions{Name: SimPoolWorkflowName})
	s.poolWorkflowIDs, s.running, s.peak = nil, 0, 0
	s.started, s.finished, s.batch = nil, nil, nil
	s.cost = map[int32]float64{}
}

// testPlan lists runs 1..n, each at its first attempt.
func testPlan(n int, budget ExperimentBudget, spent float64) ExperimentPlan {
	plan := ExperimentPlan{Budget: budget, SpentUSD: spent}
	for i := range n {
		plan.Runs = append(plan.Runs, ExperimentRunRef{RunID: int32(i + 1), RunIndex: int32(i), Attempt: 1})
	}
	return plan
}

// stub wires the experiment activities around plan.
func (s *ExperimentWorkflowTestSuite) stub(plan ExperimentPlan) {
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil).Maybe()
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			return testPoolIDOffset + in.RunID, nil
		}).Maybe()
	s.stubFinish()
}

func (s *ExperimentWorkflowTestSuite) stubFinish() {
	s.env.OnActivity(activityNameFinishExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentAttemptInput) (FinishExperimentAttemptResult, error) {
			s.finished = append(s.finished, in)
			return FinishExperimentAttemptResult{Status: ExperimentRunComplete, CostUSD: s.cost[in.RunID]}, nil
		}).Maybe()
	s.env.OnActivity(activityNameFinishExperimentBatch, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentBatchInput) (ExperimentBatchStatus, error) {
			s.batch = append(s.batch, in)
			return ExperimentBatchComplete, nil
		}).Maybe()
}

func (s *ExperimentWorkflowTestSuite) runBatch() {
	s.env.ExecuteWorkflow(SimExperimentBatchWorkflow, ExperimentBatchInput{BatchID: testBatchID})
	s.Require().True(s.env.IsWorkflowCompleted())
}

func (s *ExperimentWorkflowTestSuite) startedRuns() []int32 {
	out := []int32{}
	for _, in := range s.started {
		out = append(out, in.RunID)
	}
	return out
}

func (s *ExperimentWorkflowTestSuite) TestRunsEveryRunAsAChildPool() {
	s.stub(testPlan(3, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1}, 0))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]string{"sim-pool-101", "sim-pool-102", "sim-pool-103"}, s.poolWorkflowIDs)
	s.Equal([]int32{1, 2, 3}, s.startedRuns())
	for _, in := range s.started {
		s.Equal(int32(testBatchID), in.BatchID)
		s.Equal(int32(1), in.Attempt)
	}
	s.Len(s.finished, 3)
	s.Equal([]FinishExperimentBatchInput{{BatchID: testBatchID, Outcome: ExperimentOutcomeDone}}, s.batch)
}

// The budget reserves a full per-run cap for each run in flight: with 3
// USD, 1 USD per run and runs costing 1 USD, three runs start and the
// last two are skipped.
func (s *ExperimentWorkflowTestSuite) TestBudgetSkipsTheRunsItCannotReserve() {
	for id := int32(1); id <= 5; id++ {
		s.cost[id] = 1
	}
	s.stub(testPlan(5, ExperimentBudget{MaxCostUSD: 3, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1}, 0))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]int32{1, 2, 3}, s.startedRuns())
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeDone, s.batch[0].Outcome)
	s.Equal([]int32{4, 5}, s.batch[0].SkippedRunIDs)
}

// Spend recorded by earlier executions counts: 2.5 USD spent leaves room
// for one 0.5 USD reservation, and the run's real 0.1 USD leaves 2.6
// spent, too much for another.
func (s *ExperimentWorkflowTestSuite) TestBudgetCountsEarlierSpend() {
	s.cost[1] = 0.1
	s.stub(testPlan(3, ExperimentBudget{MaxCostUSD: 3, MaxCostUSDPerRun: 0.5, MaxConcurrentRuns: 2}, 2.5))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]int32{1}, s.startedRuns())
	s.Equal([]int32{2, 3}, s.batch[0].SkippedRunIDs)
}

// Runs whose real spend stays under the reservation free it once they
// end, so later runs still start.
func (s *ExperimentWorkflowTestSuite) TestBudgetReleasesTheReservationOfAFinishedRun() {
	for id := int32(1); id <= 4; id++ {
		s.cost[id] = 0.25
	}
	s.stub(testPlan(4, ExperimentBudget{MaxCostUSD: 2, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}, 0))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]int32{1, 2, 3, 4}, s.startedRuns())
	s.Empty(s.batch[0].SkippedRunIDs)
}

func (s *ExperimentWorkflowTestSuite) TestConcurrencyIsCapped() {
	s.stub(testPlan(5, ExperimentBudget{MaxCostUSD: 100, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}, 0))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal(2, s.peak)
	s.Len(s.poolWorkflowIDs, 5)
	s.Len(s.finished, 5)
}

// A pool workflow that fails is recorded with its error and the batch
// goes on with the next runs.
func (s *ExperimentWorkflowTestSuite) TestFailedRunIsRecordedAndTheBatchGoesOn() {
	s.pool = func(ctx workflow.Context, in SimPoolWorkflowInput) error {
		if in.PoolID == testPoolIDOffset+2 {
			return temporal.NewNonRetryableApplicationError("draft pick failed", "test", nil)
		}
		return workflow.Sleep(ctx, testPoolDuration)
	}
	s.stub(testPlan(3, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1}, 0))
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]int32{1, 2, 3}, s.startedRuns())
	s.Require().Len(s.finished, 3)
	s.Empty(s.finished[0].ChildError)
	s.Contains(s.finished[1].ChildError, "draft pick failed")
	s.Empty(s.finished[2].ChildError)
	s.Equal(ExperimentOutcomeDone, s.batch[0].Outcome)
}

// A retried StartExperimentAttempt asks for the same attempt again (the
// activity is idempotent on it) and the pool is started once.
func (s *ExperimentWorkflowTestSuite) TestRetriedAttemptStartKeepsTheAttemptNumber() {
	plan := testPlan(1, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1}, 0)
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil)
	calls := 0
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			calls++
			if calls == 1 {
				return 0, errors.New("connection reset")
			}
			return testPoolIDOffset + in.RunID, nil
		})
	s.stubFinish()
	s.runBatch()
	s.Require().NoError(s.env.GetWorkflowError())

	s.Equal([]StartExperimentAttemptInput{
		{BatchID: testBatchID, RunID: 1, Attempt: 1},
		{BatchID: testBatchID, RunID: 1, Attempt: 1},
	}, s.started)
	s.Equal([]string{"sim-pool-101"}, s.poolWorkflowIDs)
}

// Cancelling the batch cancels the running pools, waits for them, records
// their attempts, starts nothing else and leaves the unstarted runs as
// they are (no skipped list): a resume runs them.
func (s *ExperimentWorkflowTestSuite) TestCancelStopsRunningPoolsAndLeavesTheRestPending() {
	cancelled := 0
	s.pool = func(ctx workflow.Context, _ SimPoolWorkflowInput) error {
		err := workflow.Sleep(ctx, testPoolDuration)
		if temporal.IsCanceledError(err) {
			cancelled++
		}
		return err
	}
	s.stub(testPlan(4, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}, 0))
	s.env.RegisterDelayedCallback(s.env.CancelWorkflow, testPoolDuration/2)
	s.runBatch()

	s.True(temporal.IsCanceledError(s.env.GetWorkflowError()), "%v", s.env.GetWorkflowError())
	s.Equal([]int32{1, 2}, s.startedRuns())
	s.Equal(2, cancelled)
	s.Require().Len(s.finished, 2)
	for _, in := range s.finished {
		s.NotEmpty(in.ChildError)
		s.False(in.NotStarted)
	}
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeCancelled, s.batch[0].Outcome)
	s.Empty(s.batch[0].SkippedRunIDs)
}

// A cancel landing while a pool is being created leaves that pool
// unstarted: its attempt is finished as not started.
func (s *ExperimentWorkflowTestSuite) TestCancelDuringAttemptCreationDoesNotStartThePool() {
	plan := testPlan(2, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 1}, 0)
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil)
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).After(time.Minute).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			return testPoolIDOffset + in.RunID, nil
		})
	s.stubFinish()
	s.env.RegisterDelayedCallback(s.env.CancelWorkflow, time.Second)
	s.runBatch()

	s.True(temporal.IsCanceledError(s.env.GetWorkflowError()), "%v", s.env.GetWorkflowError())
	s.Equal([]int32{1}, s.startedRuns())
	s.Empty(s.poolWorkflowIDs)
	s.Equal([]FinishExperimentAttemptInput{{RunID: 1, Attempt: 1, NotStarted: true}}, s.finished)
	s.Equal(ExperimentOutcomeCancelled, s.batch[0].Outcome)
}

// cancelCountingPool is a fake pool counting the pools cancelled while
// they ran; the pool of run longRunID runs testPoolDuration, the others a
// minute.
func (s *ExperimentWorkflowTestSuite) cancelCountingPool(longRunID int32, cancelled *[]int32) {
	s.pool = func(ctx workflow.Context, in SimPoolWorkflowInput) error {
		d := time.Minute
		if in.PoolID == testPoolIDOffset+longRunID {
			d = testPoolDuration
		}
		err := workflow.Sleep(ctx, d)
		if temporal.IsCanceledError(err) {
			*cancelled = append(*cancelled, in.PoolID-testPoolIDOffset)
		}
		return err
	}
}

// A failed attempt start fails the batch only after the pools in flight
// are cancelled, awaited and their attempts recorded.
func (s *ExperimentWorkflowTestSuite) TestFailedAttemptStartCancelsAndRecordsThePoolsInFlight() {
	var cancelled []int32
	s.cancelCountingPool(1, &cancelled)
	plan := testPlan(3, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}, 0)
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil)
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			if in.RunID == 2 {
				return 0, temporal.NewNonRetryableApplicationError("spec broken", "test", nil)
			}
			return testPoolIDOffset + in.RunID, nil
		})
	s.stubFinish()
	s.runBatch()

	err := s.env.GetWorkflowError()
	s.Require().Error(err)
	s.Contains(err.Error(), "spec broken")
	s.Equal([]int32{1, 2}, s.startedRuns())
	s.Equal([]int32{1}, cancelled)
	s.Require().Len(s.finished, 1)
	s.Equal(int32(1), s.finished[0].RunID)
	s.Contains(s.finished[0].ChildError, "canceled")
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeFailed, s.batch[0].Outcome)
	s.Contains(s.batch[0].Error, "spec broken")
}

// A failed attempt record does the same: the other pool in flight is
// cancelled, awaited and recorded before the batch fails.
func (s *ExperimentWorkflowTestSuite) TestFailedAttemptRecordCancelsAndRecordsThePoolsInFlight() {
	var cancelled []int32
	s.cancelCountingPool(2, &cancelled)
	plan := testPlan(3, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 2}, 0)
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil)
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			return testPoolIDOffset + in.RunID, nil
		})
	s.env.OnActivity(activityNameFinishExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentAttemptInput) (FinishExperimentAttemptResult, error) {
			s.finished = append(s.finished, in)
			if in.RunID == 1 {
				return FinishExperimentAttemptResult{}, temporal.NewNonRetryableApplicationError("row lost", "test", nil)
			}
			return FinishExperimentAttemptResult{Status: ExperimentRunCancelled}, nil
		})
	s.env.OnActivity(activityNameFinishExperimentBatch, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentBatchInput) (ExperimentBatchStatus, error) {
			s.batch = append(s.batch, in)
			return ExperimentBatchFailed, nil
		})
	s.runBatch()

	err := s.env.GetWorkflowError()
	s.Require().Error(err)
	s.Contains(err.Error(), "row lost")
	s.Equal([]int32{1, 2}, s.startedRuns(), "run 3 never starts")
	s.Equal([]int32{2}, cancelled)
	s.Require().Len(s.finished, 2)
	s.Equal(int32(1), s.finished[0].RunID)
	s.Empty(s.finished[0].ChildError)
	s.Equal(int32(2), s.finished[1].RunID)
	s.Contains(s.finished[1].ChildError, "canceled")
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeFailed, s.batch[0].Outcome)
}

// A record that fails while aborting is left for a resume: the batch
// still fails with the start failure, and the other pools in flight are
// still recorded.
func (s *ExperimentWorkflowTestSuite) TestFailedRecordWhileAbortingKeepsTheCause() {
	var cancelled []int32
	s.pool = func(ctx workflow.Context, in SimPoolWorkflowInput) error {
		err := workflow.Sleep(ctx, testPoolDuration)
		if temporal.IsCanceledError(err) {
			cancelled = append(cancelled, in.PoolID-testPoolIDOffset)
		}
		return err
	}
	plan := testPlan(3, ExperimentBudget{MaxCostUSD: 10, MaxCostUSDPerRun: 1, MaxConcurrentRuns: 3}, 0)
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).Return(plan, nil)
	s.env.OnActivity(activityNameStartExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in StartExperimentAttemptInput) (int32, error) {
			s.started = append(s.started, in)
			if in.RunID == 3 {
				return 0, temporal.NewNonRetryableApplicationError("spec broken", "test", nil)
			}
			return testPoolIDOffset + in.RunID, nil
		})
	s.env.OnActivity(activityNameFinishExperimentAttempt, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentAttemptInput) (FinishExperimentAttemptResult, error) {
			s.finished = append(s.finished, in)
			if in.RunID == 1 {
				return FinishExperimentAttemptResult{}, temporal.NewNonRetryableApplicationError("row lost", "test", nil)
			}
			return FinishExperimentAttemptResult{Status: ExperimentRunCancelled}, nil
		})
	s.env.OnActivity(activityNameFinishExperimentBatch, mock.Anything, mock.Anything).Return(
		func(_ context.Context, in FinishExperimentBatchInput) (ExperimentBatchStatus, error) {
			s.batch = append(s.batch, in)
			return ExperimentBatchFailed, nil
		})
	s.runBatch()

	err := s.env.GetWorkflowError()
	s.Require().Error(err)
	s.Contains(err.Error(), "spec broken")
	s.NotContains(err.Error(), "row lost")
	s.ElementsMatch([]int32{1, 2}, cancelled)
	finishedRuns := []int32{}
	for _, in := range s.finished {
		finishedRuns = append(finishedRuns, in.RunID)
	}
	s.ElementsMatch([]int32{1, 2}, finishedRuns, "run 2 is recorded despite run 1's failed record")
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeFailed, s.batch[0].Outcome)
	s.Contains(s.batch[0].Error, "spec broken")
	s.NotContains(s.batch[0].Error, "row lost")
}

func (s *ExperimentWorkflowTestSuite) TestPlanLoadFailureMarksTheBatchFailed() {
	s.env.OnActivity(activityNameLoadExperimentPlan, mock.Anything, mock.Anything).
		Return(ExperimentPlan{}, temporal.NewNonRetryableApplicationError("batch row missing", "test", nil))
	s.stubFinish()
	s.runBatch()

	err := s.env.GetWorkflowError()
	s.Require().Error(err)
	s.Contains(err.Error(), "batch row missing")
	s.Require().Len(s.batch, 1)
	s.Equal(ExperimentOutcomeFailed, s.batch[0].Outcome)
	s.Contains(s.batch[0].Error, "batch row missing")
	s.Empty(s.started)
}

func TestWorkflowIDForExperimentBatch(t *testing.T) {
	assert.Equal(t, "sim-batch-42", WorkflowIDForExperimentBatch(42))
}

func TestExperimentActivityRegistrationsCoverTheMethods(t *testing.T) {
	acts := &ExperimentActivities{}
	regs := experimentActivityRegistrations(acts)
	require.Len(t, regs, 4)
	names := map[string]bool{}
	for _, r := range regs {
		names[r.name] = true
	}
	assert.Equal(t, map[string]bool{
		"LoadExperimentPlan": true, "StartExperimentAttempt": true,
		"FinishExperimentAttempt": true, "FinishExperimentBatch": true,
	}, names)
	assert.Equal(t, "SimExperimentBatchWorkflow", SimExperimentBatchWorkflowName)
}
