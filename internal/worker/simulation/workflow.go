package simulation

import (
	"fmt"
	"math/rand"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/worker/shared"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
)

// ============================================================================
// SimPoolWorkflow — orchestrator for one simulation pool's lifetime.
//
// Phases (wiki puckdb/simulation.md > "Lifecycle"):
//
//	0. Team names: one PickTeamName per agent, in parallel.
//	1. Draft: snake-order draft of every roster spot.
//	   Phases 0 and 1 are skipped on ContinueAsNew resume (input.SimDate
//	   is already set).
//	2. Season: day loop. Each iteration processes one CALENDAR day:
//	     ProcessWaivers → BuildFreeAgentPool → ManageRoster (per agent,
//	     on turn days: every day, or every 7th in a weekly pool)
//	     → SetAutopilotLineups (autopilot pools)
//	     → if FINAL games: CollectDayStats → UpdateStandings
//	   The loop runs until the window's end date, the MaxSeasonDays
//	   cap, or a ManageRoster result reporting the cost cap reached.
//	   Every ContinueAsNewDayThreshold days the workflow returns
//	   ContinueAsNewError to keep the Temporal event history bounded.
//	3. Complete: sim_pools.status flips to 'complete'.
//
// How far a pool runs is configuration, not run-time control:
// PoolConfig.StopAfter ends it cleanly (status 'complete') after the
// team-name or draft phase, and MaxSeasonDays caps the day loop. The
// only pause is the cost cap: an LLM activity that finds it reached
// pauses the pool in the DB and returns SkipReasonCostCapReached, and the
// workflow exits without completing. There are no signals, and the only
// query is the shared progress report.
//
// Determinism discipline (wiki puckdb/simulation-replay.md):
//   - All randomness threads through workflow.SideEffect to capture
//     a seed once at the relevant decision point; math/rand on top of
//     that seed is replay-safe (the seed itself is recorded in event
//     history).
//   - All wall-clock reads via workflow.Now(ctx). NEVER time.Now().
//   - All side-effecting reads/writes go through activities.
//   - Maps are NOT iterated for ordered work — the iteration order
//     would replay non-deterministically.
//
// Cancellation: workflow.Context's Done channel fires when the
// caller invokes RequestCancelWorkflow. We honor it by writing
// status='cancelled' and returning the cancel error so Temporal
// records the workflow as Cancelled (not Failed).
// ============================================================================

// ContinueAsNewDayThreshold is the calendar-day count at which the
// workflow rolls over via ContinueAsNew, keeping Temporal's event
// history bounded.
const ContinueAsNewDayThreshold = 30

// hoursPerDay converts an elapsed duration to whole calendar days for
// the season's day arithmetic. All sim dates are midnight-aligned, so
// integer division by 24 hours yields the day delta exactly.
const hoursPerDay = 24

// SimPoolWorkflowInput is the per-execution payload. Initial start
// (from createSimPool mutation): SimDate is unset (the workflow loads
// season start), DayCount=0. ContinueAsNew carries forward SimDate
// only; DayCount resets to 0 so the CAN threshold counter restarts.
type SimPoolWorkflowInput struct {
	PoolID   int32       `json:"pool_id"`
	SimDate  pgtype.Date `json:"sim_date"`
	DayCount int         `json:"day_count"`
}

// SimPoolWorkflow is the top-level workflow function.
//
// Failure modes:
//   - Unrecoverable activity errors abort the workflow (Temporal's
//     activity retry policy handles transient failures; only after
//     exhaustion does the error reach here).
//   - workflow.Context.Done fires on RequestCancelWorkflow → we
//     write status='cancelled' and return ctx.Err().
//   - Otherwise: regular-season end → write status='complete' and
//     return nil.
func SimPoolWorkflow(ctx workflow.Context, in SimPoolWorkflowInput) (retErr error) {
	logger := workflow.GetLogger(ctx)
	logger.Info("SimPoolWorkflow start",
		"pool_id", in.PoolID,
		"sim_date", in.SimDate.Time,
		"day_count", in.DayCount,
	)

	// Single cancel-cleanup hook: any phase that returns because ctx
	// is cancelled flips the pool row to 'cancelled' via a
	// disconnected context (the workflow's own ctx is already
	// cancelled and would short-circuit ExecuteActivity).
	defer func() {
		if shouldMarkCancelled(retErr) {
			cleanupCtx, cancel := workflow.NewDisconnectedContext(ctx)
			defer cancel()
			if err := writePoolStatus(cleanupCtx, in.PoolID, PoolStatusCancelled); err != nil {
				logger.Warn("Failed to write status=cancelled on cancel", "error", err)
			}
		}
	}()

	state, err := loadSimState(ctx, in)
	if err != nil {
		return fmt.Errorf("load pool state: %w", err)
	}

	tracker, err := setupTracker(ctx, in, state)
	if err != nil {
		return fmt.Errorf("setup progress tracker: %w", err)
	}

	// Cost-cap pause: an LLM activity that finds the cap reached flips
	// the pool to 'paused' in the DB (pauseForCostCap) and returns
	// SkipReasonCostCapReached. That result, recorded in history, is the
	// only pause input the workflow acts on: the phase that saw it stops
	// and the workflow exits without completing the pool. The team-name
	// phase never checks the cap.

	// Phase 0: each agent picks its team name. Runs once per workflow
	// execution (skipped on CAN resume since SimDate.Valid means we're
	// past the initial start). Activities fan out per-agent in parallel.
	if !in.SimDate.Valid {
		if err := runTeamNamePhase(ctx, &state); err != nil {
			return fmt.Errorf("team-name phase: %w", err)
		}
		if state.PoolConfig.StopAfter == StopAfterTeamName {
			logger.Info("SimPoolWorkflow exit (StopAfterTeamName)", "pool_id", in.PoolID)
			return completePoolStatusOnly(ctx, in.PoolID)
		}
	}

	// Phase 1: Draft. Skipped on CAN resume.
	if !in.SimDate.Valid {
		paused, err := runDraftPhase(ctx, &state, tracker)
		if err != nil {
			return fmt.Errorf("draft phase: %w", err)
		}
		if paused {
			logger.Info("SimPoolWorkflow exit (cost cap reached after draft)", "pool_id", in.PoolID)
			return nil
		}
		if state.PoolConfig.StopAfter == StopAfterDraft {
			logger.Info("SimPoolWorkflow exit (StopAfterDraft)", "pool_id", in.PoolID)
			return completePoolStatusOnly(ctx, in.PoolID)
		}
		in.SimDate = state.SeasonStartDate
	}

	// Phase 2: Season day loop.
	paused, err := runSeasonPhase(ctx, &in, &state, tracker)
	if err != nil {
		// ContinueAsNew is signaled via a sentinel error from
		// runSeasonPhase — propagate as-is so Temporal recognizes it.
		return err
	}
	if paused {
		// Cost-cap pause mid-season: the cost-cap activity already
		// flipped the pool to 'paused'. Do NOT fall through to
		// completePool, which would overwrite that status with
		// 'complete'.
		logger.Info("SimPoolWorkflow exit (cost cap reached during season)", "pool_id", in.PoolID)
		return nil
	}

	// Phase 3: Complete.
	if err := completePool(ctx, in.PoolID, tracker); err != nil {
		return fmt.Errorf("complete phase: %w", err)
	}
	logger.Info("SimPoolWorkflow complete", "pool_id", in.PoolID)
	return nil
}

// shouldMarkCancelled reports whether a workflow that returned retErr
// ended because of a genuine cancellation, as opposed to a
// ContinueAsNew rollover or a normal completion. This gates the
// cancel-cleanup defer's status='cancelled' write.
//
// retErr also carries workflow.NewContinueAsNewError on the 30-day
// rollover; a cancel arriving in the same decision window as a CAN
// would otherwise (under a bare `ctx.Err() != nil` check) mark a
// still-continuing pool cancelled. We exclude CAN explicitly and
// require a real CanceledError so only an actual cancellation counts.
func shouldMarkCancelled(retErr error) bool {
	if retErr == nil {
		return false
	}
	if workflow.IsContinueAsNewError(retErr) {
		return false
	}
	return temporal.IsCanceledError(retErr)
}

// simState is the workflow's view of the pool, built once from
// LoadPoolStateActivity and read-only afterwards.
type simState struct {
	PoolID     int32
	PoolConfig PoolConfig
	AgentIDs   []int32
	Agents     []AgentConfig
	// AgentConfigByID indexes Agents by agent ID — built once in
	// loadSimState from the parallel AgentIDs/Agents slices so the
	// draft and daily-turn loops can resolve an AgentConfig with an
	// O(1) lookup instead of an O(agents) scan per pick/turn.
	AgentConfigByID map[int32]AgentConfig
	// AgentNotes is parallel to AgentIDs — initial sim_agents.notes
	// values at workflow boot. The runDraftPhase loop maintains its
	// own mutable notesByAgent map keyed by agentID; the entries here
	// just seed it.
	AgentNotes      []string
	SeasonStartDate pgtype.Date
	SeasonEndDate   pgtype.Date
	TotalDays       int
}

// loadSimState calls LoadPoolStateActivity and computes derived
// quantities (TotalDays).
func loadSimState(ctx workflow.Context, in SimPoolWorkflowInput) (simState, error) {
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions())
	var res LoadPoolStateResult
	if err := workflow.ExecuteActivity(ctx, activityNameLoadPoolState, LoadPoolStateInput{PoolID: in.PoolID}).Get(ctx, &res); err != nil {
		return simState{}, err
	}
	totalDays := 0
	if res.SeasonStartDate.Valid && res.SeasonEndDate.Valid {
		// Inclusive of both endpoints — every calendar day in the
		// regular season gets one iteration of the day loop.
		days := int(res.SeasonEndDate.Time.Sub(res.SeasonStartDate.Time).Hours()/hoursPerDay) + 1
		if days > 0 {
			totalDays = days
		}
	}
	agentConfigByID := make(map[int32]AgentConfig, len(res.AgentIDs))
	for i, id := range res.AgentIDs {
		agentConfigByID[id] = res.Agents[i]
	}
	return simState{
		PoolID:          in.PoolID,
		PoolConfig:      res.PoolConfig,
		AgentIDs:        res.AgentIDs,
		Agents:          res.Agents,
		AgentConfigByID: agentConfigByID,
		AgentNotes:      res.AgentNotes,
		SeasonStartDate: res.SeasonStartDate,
		SeasonEndDate:   res.SeasonEndDate,
		TotalDays:       totalDays,
	}, nil
}

// setupTracker initializes (or rehydrates from Redis on CAN) the
// progress tracker. Two groups:
//   - Group 0 "Draft": Total = num_teams × draft_rounds.
//   - Group 1 "Season": Total = total calendar days.
func setupTracker(ctx workflow.Context, in SimPoolWorkflowInput, state simState) (*shared.ReportTracker, error) {
	if !in.SimDate.Valid && in.DayCount == 0 {
		// First run — fresh tracker.
		return shared.InitTracker(ctx, NewProgressReport(state))
	}
	// CAN resume — rehydrate from Redis. Falls back to a fresh
	// tracker if Redis is empty (e.g., the first CAN of a workflow
	// that pre-dates the tracker's introduction).
	tracker, err := shared.LoadReportTracker(ctx)
	if err != nil {
		workflow.GetLogger(ctx).Warn("LoadReportTracker failed, falling back to fresh tracker", "error", err)
		return shared.InitTracker(ctx, NewProgressReport(state))
	}
	if err := tracker.RegisterQueryHandler(ctx); err != nil {
		return nil, err
	}
	return tracker, nil
}

// NewProgressReport builds the two-group progress report for a sim
// pool. Exported so cmd/worker.go and tests can construct identical
// reports.
func NewProgressReport(state simState) *shared.ProgressReport {
	draftTotal := state.PoolConfig.NumTeams * state.PoolConfig.DraftRounds
	seasonTotal := state.TotalDays
	total := draftTotal + seasonTotal
	return &shared.ProgressReport{
		Total: total,
		Groups: []shared.ProgressGroup{
			{
				Header: "Draft",
				Bars:   []shared.ProgressBar{{Total: draftTotal}},
			},
			{
				Header: "Season",
				Bars:   []shared.ProgressBar{{Total: seasonTotal}},
			},
		},
	}
}

// ============================================================================
// Phase 0 — Team names
// ============================================================================

// runTeamNamePhase fires PickTeamName for every agent in parallel
// and waits for all to complete, in dispatch order. Failures bubble
// up — without a committed team name we don't proceed to the draft.
func runTeamNamePhase(ctx workflow.Context, state *simState) error {
	futures := make([]workflow.Future, len(state.AgentIDs))
	for i, agentID := range state.AgentIDs {
		actx := workflow.WithActivityOptions(ctx, turnActivityOptions(state.Agents[i]))
		futures[i] = workflow.ExecuteActivity(actx, activityNamePickTeamName, PickTeamNameInput{
			PoolID:      state.PoolID,
			AgentID:     agentID,
			AgentConfig: state.Agents[i],
			NumTeams:    state.PoolConfig.NumTeams,
		})
	}
	for i, f := range futures {
		var res PickTeamNameResult
		if err := f.Get(ctx, &res); err != nil {
			return fmt.Errorf("pick team name for agent %d: %w", state.AgentIDs[i], err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}

// ============================================================================
// Phase 1 — Draft
// ============================================================================

// runDraftPhase runs the snake-order draft for every roster spot.
// Sequential per-pick (LLM agents take turns, snake order); cancel
// is observed between picks via ctx.Err(). paused reports that a pick
// returned SkipReasonCostCapReached and the draft stopped there.
func runDraftPhase(
	ctx workflow.Context,
	state *simState,
	tracker *shared.ReportTracker,
) (bool, error) {
	logger := workflow.GetLogger(ctx)
	tracker.StartGroup(ctx, 0)

	candidates, err := loadDraftCandidates(ctx, *state)
	if err != nil {
		return false, err
	}

	// Randomize draft order via SideEffect-captured seed. SideEffect
	// runs fn once and records the result in event history; replay
	// reads it back instead of re-running fn, so the shuffle is
	// deterministic.
	// A seeded (experiment) pool keeps the order its agents were created
	// with: LoadPoolState lists them by their stored draft_position.
	round1 := append([]int32(nil), state.AgentIDs...)
	if state.PoolConfig.Seed == nil {
		if err := shuffleAgents(ctx, round1, "draft-order"); err != nil {
			return false, err
		}
	}
	// Persist the shuffled order to sim_agents.draft_position so the
	// API/CLI can show "currently picking" without querying the workflow.
	recordCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())
	if err := workflow.ExecuteActivity(recordCtx, activityNameRecordDraftOrder, RecordDraftOrderInput{AgentIDs: round1}).Get(ctx, nil); err != nil {
		return false, fmt.Errorf("record draft order: %w", err)
	}

	rounds := state.PoolConfig.DraftRounds
	if rounds <= 0 {
		// Defensive: a zero-round draft is a configuration error,
		// but we don't want to deadlock — log + skip.
		logger.Warn("DraftRounds is zero — skipping Phase 1")
		tracker.CompleteGroup(ctx, 0, "Draft skipped (no rounds configured)")
		return false, nil
	}

	taken := map[int64]struct{}{}
	picksByAgent := map[int32][]int64{}
	notesByAgent := map[int32]string{}
	for i, id := range state.AgentIDs {
		if i < len(state.AgentNotes) {
			notesByAgent[id] = state.AgentNotes[i]
		}
	}
	candidateByID := buildCandidateLookup(candidates)
	pickNumber := 0

	// Snake order built from round1 ordering.
	pickOrder := SnakeDraftOrder(round1, rounds)

	for _, agentID := range pickOrder {
		if err := ctx.Err(); err != nil {
			return false, err
		}

		pickNumber++
		round := ((pickNumber - 1) / state.PoolConfig.NumTeams) + 1
		pick := ((pickNumber - 1) % state.PoolConfig.NumTeams) + 1
		input := assembleDraftPickInput(*state, agentID, int32(round), int32(pick), candidates, taken, picksByAgent[agentID], notesByAgent[agentID], candidateByID)
		ctx2 := workflow.WithActivityOptions(ctx, turnActivityOptions(input.AgentConfig))
		var res DraftPickResult
		if err := workflow.ExecuteActivity(ctx2, activityNameDraftPick, input).Get(ctx, &res); err != nil {
			return false, fmt.Errorf("draft pick %d (agent %d): %w", pickNumber, agentID, err)
		}
		if res.PlayerID > 0 {
			taken[res.PlayerID] = struct{}{}
			picksByAgent[agentID] = append(picksByAgent[agentID], res.PlayerID)
		}
		// The activity may have updated notes via the agent's
		// `update_notes` tool calls. Capture the latest so the next
		// pick's prompt reflects what the agent wrote.
		if res.NotesUpdated {
			notesByAgent[agentID] = res.Notes
		}
		tracker.IncrementBar(ctx, shared.BarRef{Group: 0})

		// Cost-cap exit: the tripped pick already paused the pool.
		// Stop executing picks — every later pick would only find the
		// cap reached again — and tell the caller to exit paused.
		if res.SkipReason == SkipReasonCostCapReached {
			logger.Info("Draft phase exit (cost cap reached)", "pick_number", pickNumber)
			return true, nil
		}
	}

	tracker.CompleteGroup(ctx, 0, fmt.Sprintf("Draft complete in %s", tracker.GetElapsed(ctx, 0)))
	return false, nil
}

// loadDraftCandidates fetches the prior-season ranked skater and
// goalie candidates (LoadDraftCandidatesActivity).
func loadDraftCandidates(ctx workflow.Context, state simState) (LoadDraftCandidatesResult, error) {
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions())
	var res LoadDraftCandidatesResult
	if err := workflow.ExecuteActivity(ctx, activityNameLoadDraftCandidates, LoadDraftCandidatesInput{
		Season: int32(state.PoolConfig.Season),
	}).Get(ctx, &res); err != nil {
		return LoadDraftCandidatesResult{}, err
	}
	return res, nil
}

// buildCandidateLookup indexes candidates by player ID so the workflow
// can resolve a freshly-drafted PlayerID back to (Name, Position) for
// the per-agent DraftRosterRow without an extra DB roundtrip.
func buildCandidateLookup(candidates LoadDraftCandidatesResult) map[int64]DraftablePlayer {
	out := make(map[int64]DraftablePlayer, len(candidates.Skaters)+len(candidates.Goalies))
	for _, s := range candidates.Skaters {
		out[s.PlayerID] = s.draftable()
	}
	for _, g := range candidates.Goalies {
		out[g.PlayerID] = g.draftable()
	}
	return out
}

// assembleDraftPickInput constructs the input to one DraftPickActivity
// call. The DraftPrompt's candidate lists are computed here via
// SelectAvailableByPosition over the workflow-loaded candidates minus
// the per-pool `taken` set; YourRoster / SlotsRemaining come from
// picksByAgent (agent-local draft state) joined against the candidate
// lookup.
func assembleDraftPickInput(
	state simState,
	agentID, round, pick int32,
	candidates LoadDraftCandidatesResult,
	taken map[int64]struct{},
	agentPicks []int64,
	agentNotes string,
	lookup map[int64]DraftablePlayer,
) DraftPickInput {
	availableIDs := make([]int64, 0, len(candidates.Skaters)+len(candidates.Goalies))
	for _, s := range candidates.Skaters {
		if _, t := taken[s.PlayerID]; !t {
			availableIDs = append(availableIDs, s.PlayerID)
		}
	}
	for _, g := range candidates.Goalies {
		if _, t := taken[g.PlayerID]; !t {
			availableIDs = append(availableIDs, g.PlayerID)
		}
	}
	takenSlice := make([]int64, 0, len(taken))
	for id := range taken {
		takenSlice = append(takenSlice, id)
	}
	slices.Sort(takenSlice)

	byPosition, bestAvailable := SelectAvailableByPosition(candidates.Skaters, candidates.Goalies, taken)
	yourRoster := make([]DraftRosterRow, 0, len(agentPicks))
	for i, pid := range agentPicks {
		dp, ok := lookup[pid]
		if !ok {
			continue
		}
		yourRoster = append(yourRoster, DraftRosterRow{
			Player:   dp.Player,
			ID:       dp.ID,
			Position: dp.Position,
			// Drafted players land on BN per "Slot rules"; the agent
			// sets lineup separately on day 1.
			Slot: string(SlotBN),
			Pick: i + 1,
		})
	}

	return DraftPickInput{
		TurnScope: state.turnScope(agentID, state.SeasonStartDate),
		Round:     round,
		Pick:      pick,
		DraftPrompt: DraftPromptInput{
			DraftInfo: DraftInfo{
				Round:          int(round),
				Pick:           int(pick),
				OverallPick:    int((round-1)*int32(state.PoolConfig.NumTeams) + pick),
				TotalPicks:     state.PoolConfig.NumTeams * state.PoolConfig.DraftRounds,
				NextPickIn:     0,
				SnakeDirection: SnakeDirection(int(round)),
			},
			YourRoster:           yourRoster,
			SlotsRemaining:       computeSlotsRemaining(state.PoolConfig, agentPicks, lookup),
			AvailableByPosition:  byPosition,
			BestAvailableOverall: bestAvailable,
			Notes:                agentNotes,
		},
		AvailableIDs:  availableIDs,
		RankedSkaters: candidates.Skaters,
		RankedGoalies: candidates.Goalies,
		Taken:         takenSlice,
	}
}

// ============================================================================
// Phase 2 — Season day loop
// ============================================================================

// continueAsNewError is the sentinel runSeasonPhase returns when it
// decides to roll over the workflow. The caller (SimPoolWorkflow)
// just propagates it; Temporal recognizes the type and starts a
// new execution.
//
// We use workflow.NewContinueAsNewError directly rather than wrapping
// it — wrapping confuses Temporal's identity check.

// runSeasonPhase is the day loop. The bool return is true when the
// loop exited because a ManageRoster turn reported the cost cap reached
// (processOneDay) — the caller must NOT complete the pool in that case
// (the cost-cap activity already wrote status='paused'). Returns a
// ContinueAsNewError when the absolute-day count hits the threshold,
// the cancel error if the workflow was cancelled, or (false, nil) when
// sim_date passes the season's end / the MaxSeasonDays cap.
//
// MaxSeasonDays and the ContinueAsNew threshold are both measured
// against days elapsed from SeasonStartDate, NOT in.DayCount —
// in.DayCount resets to 0 on every ContinueAsNew, so a cap >= the
// threshold would otherwise never trip.
func runSeasonPhase(
	ctx workflow.Context,
	in *SimPoolWorkflowInput,
	state *simState,
	tracker *shared.ReportTracker,
) (bool, error) {
	logger := workflow.GetLogger(ctx)
	tracker.StartGroup(ctx, 1)

	for {
		if err := ctx.Err(); err != nil {
			logger.Info("Season phase cancelled", "sim_date", in.SimDate.Time)
			// Status flip happens in SimPoolWorkflow's deferred
			// cancel-cleanup hook.
			return false, err
		}

		// Absolute days elapsed since the season start. ContinueAsNew
		// resets in.DayCount to 0 every ContinueAsNewDayThreshold days,
		// so day-based gates measure against this value instead.
		elapsedDays := daysElapsed(state.SeasonStartDate, in.SimDate)

		// End-of-season exit. EITHER the configured season end date
		// has passed, OR the MaxSeasonDays cap has been reached.
		if state.SeasonEndDate.Valid && in.SimDate.Time.After(state.SeasonEndDate.Time) {
			tracker.CompleteGroup(ctx, 1, fmt.Sprintf("Season complete in %s", tracker.GetElapsed(ctx, 1)))
			return false, nil
		}
		if state.PoolConfig.MaxSeasonDays > 0 && elapsedDays >= state.PoolConfig.MaxSeasonDays {
			tracker.CompleteGroup(ctx, 1, fmt.Sprintf("Season capped at %d days", state.PoolConfig.MaxSeasonDays))
			return false, nil
		}

		// Process one day. Bracket with workflow.Now reads to feed
		// the day-duration metric — workflow.Now is deterministic
		// across replay (recorded in event history), so capturing
		// start/end here doesn't break determinism.
		dayStart := workflow.Now(ctx)
		costCapReached, err := processOneDay(ctx, state, in.SimDate)
		if err != nil {
			return false, fmt.Errorf("process day %s: %w", in.SimDate.Time.Format(time.DateOnly), err)
		}
		dayDuration := workflow.Now(ctx).Sub(dayStart)

		// Telemetry activity — observes the day-duration histogram.
		// A metric-write failure must NOT abort the season, so the
		// activity's own error is intentionally discarded. But a cancel
		// that lands while it runs surfaces via ctx, so we re-check
		// ctx.Err() immediately after and stop before mutating one more
		// day of state (simDate/DayCount/progress bar).
		recordCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())
		_ = workflow.ExecuteActivity(recordCtx, activityNameRecordDayDuration, RecordDayDurationInput{
			PoolID:          in.PoolID,
			DurationSeconds: dayDuration.Seconds(),
		}).Get(ctx, nil)
		if err := ctx.Err(); err != nil {
			logger.Info("Season phase cancelled (after day-duration)", "sim_date", in.SimDate.Time)
			return false, err
		}

		in.SimDate = addDays(in.SimDate, 1)
		in.DayCount++
		tracker.IncrementBar(ctx, shared.BarRef{Group: 1})

		// Cost-cap exit between days, after the day's telemetry and
		// progress: the check's position is part of the command sequence,
		// so recorded histories replay with the same commands. The cost-cap activity already flipped
		// sim_pools.status to 'paused' in the DB; we just need to stop
		// running — and tell the caller NOT to complete the pool (which
		// would clobber 'paused').
		if costCapReached {
			logger.Info("Season phase exit (cost cap reached)", "sim_date", in.SimDate.Time)
			return true, nil
		}

		if in.DayCount >= ContinueAsNewDayThreshold {
			next := SimPoolWorkflowInput{
				PoolID:   in.PoolID,
				SimDate:  in.SimDate,
				DayCount: 0,
			}
			logger.Info("Phase 2 ContinueAsNew", "sim_date", next.SimDate.Time)
			return false, workflow.NewContinueAsNewError(ctx, SimPoolWorkflowName, next)
		}
	}
}

// daysElapsed returns the number of whole calendar days between start
// and current (current − start). Both are sim dates; the result is
// the absolute day index into the season, stable across ContinueAsNew
// boundaries (unlike SimPoolWorkflowInput.DayCount, which resets to 0
// on every rollover). Returns 0 when either date is invalid.
func daysElapsed(start, current pgtype.Date) int {
	if !start.Valid || !current.Valid {
		return 0
	}
	return int(current.Time.Sub(start.Time).Hours() / hoursPerDay)
}

// processOneDay runs the activity sequence for one calendar day.
// Order (wiki puckdb/simulation.md > "Day loop"):
//
//  1. ProcessWaiversActivity (claims due today)
//  2. BuildFreeAgentPoolActivity (one query, shared across agents)
//  3. BuildManageRosterContextActivity then ManageRosterActivity per
//     agent, sequentially in randomized order, on a turn day only
//     (PoolConfig.IsTurnDay: every day, or every 7th day of a weekly
//     pool)
//  4. SetAutopilotLineupsActivity, in a LineupModeAutopilot pool only
//  5. CollectDayStatsActivity (skipped result when no FINAL games)
//  6. UpdateStandingsActivity (only if step 5 scored the day)
//
// The bool return is true when an agent's ManageRoster reported the
// cost cap reached: the day stops right there (steps 4-6 are skipped)
// and the caller exits paused.
func processOneDay(
	ctx workflow.Context,
	state *simState,
	simDate pgtype.Date,
) (bool, error) {
	dbCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())

	if err := workflow.ExecuteActivity(dbCtx, activityNameProcessWaivers, ProcessWaiversInput{
		PoolID:  state.PoolID,
		SimDate: simDate,
	}).Get(ctx, nil); err != nil {
		return false, fmt.Errorf("process waivers: %w", err)
	}

	var faRes BuildFreeAgentPoolResult
	if err := workflow.ExecuteActivity(dbCtx, activityNameBuildFreeAgentPool, BuildFreeAgentPoolInput{
		PoolID:     state.PoolID,
		Season:     int32(state.PoolConfig.Season),
		SimDate:    simDate,
		WaiverDays: int32(state.PoolConfig.WaiverDays),
	}).Get(ctx, &faRes); err != nil {
		return false, fmt.Errorf("build free agent pool: %w", err)
	}

	if state.PoolConfig.IsTurnDay(state.SeasonStartDate, simDate) {
		costCapReached, err := runAgentTurns(ctx, state, simDate, faRes.PlayerIDs)
		if err != nil || costCapReached {
			return costCapReached, err
		}
	}

	// Lineup autopilot: after every agent's turn (their adds land on BN
	// and get slotted here), before the day is scored.
	if state.PoolConfig.Autopilot() {
		if err := workflow.ExecuteActivity(dbCtx, activityNameSetAutopilotLineups, SetAutopilotLineupsInput{
			PoolID:     state.PoolID,
			SimDate:    simDate,
			PoolConfig: state.PoolConfig,
			AgentIDs:   state.AgentIDs,
		}).Get(ctx, nil); err != nil {
			return false, fmt.Errorf("set autopilot lineups: %w", err)
		}
	}

	return false, collectAndScoreDay(ctx, state, simDate)
}

// runAgentTurns gives every agent its ManageRoster turn of simDate,
// sequentially in a randomized order (a seeded pool's derived from its
// seed). The bool return is true when an
// agent's turn reported the cost cap reached; the remaining agents are
// then skipped.
func runAgentTurns(ctx workflow.Context, state *simState, simDate pgtype.Date, freeAgents []int64) (bool, error) {
	dbCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())

	// Agent processing order: a seeded (experiment) pool derives it from
	// its seed and the day offset (seededOrder, no SideEffect); any other
	// pool shuffles it with the same SideEffect mechanism as Phase 1, the
	// "kind" string differentiating this seed in the event history from
	// the draft-order one.
	order := append([]int32(nil), state.AgentIDs...)
	if seed := state.PoolConfig.Seed; seed != nil {
		seededOrder(order, *seed, daysElapsed(state.SeasonStartDate, simDate))
	} else if err := shuffleAgents(ctx, order, "daily-agent-order"); err != nil {
		return false, err
	}

	for _, agentID := range order {
		var input ManageRosterInput
		if err := workflow.ExecuteActivity(dbCtx, activityNameBuildManageRosterContext, BuildManageRosterContextInput{
			TurnScope:  state.turnScope(agentID, simDate),
			FreeAgents: freeAgents,
			LastDay:    state.PoolConfig.LastWindowDay(state.SeasonStartDate, state.SeasonEndDate),
		}).Get(ctx, &input); err != nil {
			return false, fmt.Errorf("build daily context (agent %d): %w", agentID, err)
		}
		var res ManageRosterResult
		llmCtx := workflow.WithActivityOptions(ctx, turnActivityOptions(state.AgentConfigByID[agentID]))
		if err := workflow.ExecuteActivity(llmCtx, activityNameManageRoster, input).Get(ctx, &res); err != nil {
			return false, fmt.Errorf("manage roster (agent %d): %w", agentID, err)
		}

		// Cost-cap exit: the first agent to trip the cap already paused
		// the pool (pauseForCostCap). Mirror the draft loop — stop
		// processing the remaining agents, which would only find the
		// cap reached again, and let runSeasonPhase exit paused at the
		// end of the day's iteration.
		if res.SkipReason == SkipReasonCostCapReached {
			workflow.GetLogger(ctx).Info("Daily loop exit (cost cap reached)",
				"sim_date", simDate.Time, "agent_id", agentID)
			return true, nil
		}
	}
	return false, nil
}

// collectAndScoreDay scores simDate: CollectDayStats, then
// UpdateStandings when the day had games to score.
func collectAndScoreDay(ctx workflow.Context, state *simState, simDate pgtype.Date) error {
	dbCtx := workflow.WithActivityOptions(ctx, defaultActivityOptions())

	// CollectDayStats + UpdateStandings only fire if FINAL games
	// landed on this date. CollectDayStats's own no-games branch
	// returns Skipped — but we'd still pay the round-trip and the
	// per-agent loop. Avoid both by leaning on CollectDayStats's
	// SkipReasonNoGames result.
	var collectRes CollectDayStatsResult
	if err := workflow.ExecuteActivity(dbCtx, activityNameCollectDayStats, CollectDayStatsInput{
		PoolID:   state.PoolID,
		Season:   int32(state.PoolConfig.Season),
		SimDate:  simDate,
		AgentIDs: state.AgentIDs,
	}).Get(ctx, &collectRes); err != nil {
		return fmt.Errorf("collect day stats: %w", err)
	}
	if !collectRes.Skipped {
		if err := workflow.ExecuteActivity(dbCtx, activityNameUpdateStandings, UpdateStandingsInput{
			PoolID:   state.PoolID,
			SimDate:  simDate,
			AgentIDs: state.AgentIDs,
		}).Get(ctx, nil); err != nil {
			return fmt.Errorf("update standings: %w", err)
		}
	}
	return nil
}

// shuffleAgents Fisher-Yates-shuffles ids in place using a seed
// captured via workflow.SideEffect. Each call to SideEffect records
// the seed in event history, so a replay reads back the same seed
// and produces the same shuffle.
//
// kind is a free-form label that disambiguates SideEffects in the
// same workflow execution (Temporal records SideEffects positionally,
// but human-readable telemetry helps when tracing replay-failure
// stack traces).
func shuffleAgents(ctx workflow.Context, ids []int32, kind string) error {
	enc := workflow.SideEffect(ctx, func(ctx workflow.Context) any {
		return workflow.Now(ctx).UnixNano()
	})
	var seed int64
	if err := enc.Get(&seed); err != nil {
		return fmt.Errorf("capture %s seed: %w", kind, err)
	}
	rng := rand.New(rand.NewSource(seed))
	rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	return nil
}

// ============================================================================
// Phase 3 — Complete
// ============================================================================

// completePool flips status to 'complete' and exits cleanly. Used by
// the normal end-of-season path, which has StartGroup-ed the Season
// group (group 1) so CompleteGroup on it is well-formed.
func completePool(ctx workflow.Context, poolID int32, tracker *shared.ReportTracker) error {
	tracker.CompleteGroup(ctx, 1, fmt.Sprintf("Season complete in %s", tracker.GetElapsed(ctx, 1)))
	return writePoolStatus(ctx, poolID, PoolStatusComplete)
}

// completePoolStatusOnly flips the pool to 'complete' WITHOUT touching
// the Season progress group. Used by the pre-season StopAfter exits
// (StopAfterTeamName, StopAfterDraft), which never StartGroup-ed the
// Season group: CompleteGroup(ctx, 1) there would emit a bogus "Season
// complete" event and read an unstarted (zero) group timer.
func completePoolStatusOnly(ctx workflow.Context, poolID int32) error {
	return writePoolStatus(ctx, poolID, PoolStatusComplete)
}

// writePoolStatus dispatches to SetPoolStatusActivity, which wraps
// UpdateSimPoolStatus. The workflow can't write to Postgres directly
// (deterministic-replay constraint), so status flips after draft,
// on cancel, and on completion all hop through the activity layer.
func writePoolStatus(ctx workflow.Context, poolID int32, status PoolStatus) error {
	ctx = workflow.WithActivityOptions(ctx, defaultActivityOptions())
	return workflow.ExecuteActivity(ctx, activityNameSetPoolStatus, SetPoolStatusInput{
		PoolID: poolID,
		Status: status,
	}).Get(ctx, nil)
}

// ============================================================================
// Activity options
// ============================================================================

// defaultActivityOptions cover read-only / fast DB activities.
// Generous timeout because Postgres can occasionally be slow.
func defaultActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    1 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    30 * time.Second,
			MaximumAttempts:    5,
		},
	}
}

// llmActivityOptions cover LLM-driven activities (DraftPick, ManageRoster).
// LLM calls are slow (multi-second) and must respect the per-agent
// timeout configured in AgentConfig.TimeoutSeconds. We allow ample
// StartToClose so the activity has room to retry internally before
// Temporal gives up. Retries here are reduced to 2 because LLM
// failures are usually persistent (rate limits, model outage); the
// activity's agent loop already lets the model retry a rejected tool
// call within the turn.
//
// WaitForCancellation=true makes a workflow-level cancel propagate
// into the activity's context.Done(), so an in-flight LLM call can
// abort early instead of running to its StartToCloseTimeout.
func llmActivityOptions() workflow.ActivityOptions {
	return workflow.ActivityOptions{
		StartToCloseTimeout: 5 * time.Minute,
		WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval:    2 * time.Second,
			BackoffCoefficient: 2.0,
			MaximumInterval:    1 * time.Minute,
			MaximumAttempts:    2,
		},
	}
}
