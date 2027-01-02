// Package graph implements the gqlgen resolvers for the *.graphqls schema
// files (schema.graphqls, data.graphqls, draft.graphqls,
// draft_board.graphqls, simulation.graphqls, maurice_reporting.graphqls):
// Resolver holds the
// shared dependencies (database pool, Redis, Temporal client, the
// draftrank/draftboard services, Maurice), schema.resolvers.go,
// data.resolvers.go, maurice_reporting.resolvers.go and
// draft*.resolvers.go/simulation.resolvers.go
// implement the generated query/mutation interfaces, and
// workflow_start.go/convert.go/draft_convert.go
// hold the shared start/cancel plumbing and GraphQL-shape conversions.
// Run `go tool gqlgen generate` after editing a schema file: it adds
// `panic("not implemented")` stubs for new fields to the *.resolvers.go
// files above (hand-written implementations there are preserved across
// regeneration) and fully rewrites graph/generated and graph/model, which
// must never be hand-edited.
package graph

//go:generate go run github.com/99designs/gqlgen generate

import (
	"bytes"
	"context"
	"encoding/gob"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/redis/go-redis/v9"
	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/draftboard"
	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/maurice"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/sperano/puckdb/internal/worker/workflow"
	temporalEnums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

// Imports are managed by goimports

// txBeginner is the subset of *pgxpool.Pool the resolver needs to run a
// multi-statement write atomically (createSimPool). Kept as an interface so
// the resolver doesn't hard-depend on pgxpool and tests can inject a fake.
type txBeginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Resolver holds the dependencies used by GraphQL resolvers. MauriceService
// may be nil when Maurice AI chat is not configured — resolvers that need it
// return errMauriceNotConfigured. Queries may be nil when the resolver is
// constructed without a live database connection — data queries then return
// errors rather than panicking. DB is the pgx pool used for resolvers that
// need an explicit transaction (createSimPool); it may be nil when the
// resolver is constructed without a live database connection, in which case
// those mutations return errDatabaseNotConfigured. TemporalClient and
// RedisClient are required.
type Resolver struct {
	TemporalClient client.Client
	RedisClient    *redis.Client
	MauriceService maurice.Service
	// MauriceTeams lets a Maurice user pick their own Yahoo teams; nil when
	// there is no database (the team picker fields then fail).
	MauriceTeams MauriceTeamPicker
	// MauriceTimezones reads and sets the caller's own time zone (mauriceMe,
	// mauriceSetTimezone); nil when there is no database (mauriceMe then
	// gives none, mauriceSetTimezone fails).
	MauriceTimezones MauriceTimezones
	// TeamOffers resets users' team picker offer for the @admin
	// resetTeamOffer mutations; nil when there is no database (they then
	// fail).
	TeamOffers TeamOfferResetter
	Queries    *sqlcdb.Queries
	DB         txBeginner
	// Draft serves draft rankings; nil when there is no database.
	Draft *draftrank.Service
	// DraftBoard composes persisted live sessions, rankings and recovery controls.
	DraftBoard *draftboard.Service
	// PublicURL is the server's external base URL, prefixed to the Yahoo
	// login link; empty leaves the link relative.
	PublicURL string
	// YahooSeasons loads the seasons.yaml leagues listed by draftLeagues;
	// nil lists only leagues with imported rules.
	YahooSeasons func() (config.YahooSeasonsMap, error)
	// MauriceReporting serves the @mauriceReporting fields; nil when there
	// is no database.
	MauriceReporting MauriceReportingReader
	// MauriceMembers serves the @mauriceMembersAdmin fields; nil when there
	// is no database.
	MauriceMembers MauriceMembersAdmin
	// Replay builds the replayTimeline field's timelines; nil when there is
	// no database.
	Replay ReplayTimelineReader
	// GameStory serves calibrated win probability for the replay page.
	GameStory GameStoryReader
	// ReplayFantasy serves the replay's fantasy-team night view, scoped by
	// the caller's Yahoo team links; nil when there is no database.
	ReplayFantasy ReplayFantasyReader
	// Documentary serves league-scoped season stories for linked users.
	Documentary DocumentaryReader
	// SimReports builds strategy lab batch reports; nil when there is no
	// database.
	SimReports SimExperimentReporter
	// XG serves bounded precomputed shot maps and quality aggregates.
	XG XGReader
}

var temporalStatusToGQL = map[temporalEnums.WorkflowExecutionStatus]model.TemporalWorkflowStatus{
	temporalEnums.WORKFLOW_EXECUTION_STATUS_UNSPECIFIED:      model.TemporalWorkflowStatusUnspecified,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_RUNNING:          model.TemporalWorkflowStatusRunning,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_COMPLETED:        model.TemporalWorkflowStatusCompleted,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_FAILED:           model.TemporalWorkflowStatusFailed,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_CANCELED:         model.TemporalWorkflowStatusCanceled,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_TERMINATED:       model.TemporalWorkflowStatusTerminated,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_CONTINUED_AS_NEW: model.TemporalWorkflowStatusContinuedAsNew,
	temporalEnums.WORKFLOW_EXECUTION_STATUS_TIMED_OUT:        model.TemporalWorkflowStatusTimedOut,
}

// Simple long-running workflows that need no input conversion, and their
// admin-queue counterparts, have no dedicated resolver.go wrapper: the
// schema.resolvers.go field methods call executeWorkflow / executeAdminWorkflow
// / cancelWorkflow / getWorkflowResult / queryProgressReport directly with the
// workflow's shared.WorkflowID* / worker/admin constant. Only workflows that
// need real input-shape conversion (processPlayers, fetchPlayerLandings,
// fetchAssets) or extra post-processing (processPlayersResultData) get a
// resolver.go method.

func (r *Resolver) processPlayers(ctx context.Context, input *model.ProcessPlayersInput) (bool, error) {
	// Convert GraphQL input to workflow input
	workflowInput := &workflow.ProcessPlayersInput{}
	if input != nil {
		workflowInput.BatchSize = input.BatchSize
		workflowInput.Concurrency = input.Concurrency
	}
	return r.executeWorkflow(ctx, workflow.WorkflowIDProcessPlayers, workflow.ProcessPlayersWorkflow, workflowInput)
}

func (r *Resolver) processPlayersResultData(ctx context.Context) (*model.ProcessPlayersResultData, error) {
	run := r.TemporalClient.GetWorkflow(ctx, workflow.WorkflowIDProcessPlayers, "")

	var result workflow.ProcessPlayersResult
	if err := run.Get(ctx, &result); err != nil {
		return nil, err
	}
	return processPlayersResultModel(result), nil
}

// processPlayersResultModel converts a ProcessPlayers result to its GraphQL
// model. A result recorded before TrulyUnmatchedCount existed decodes it as
// 0 while listing every truly unmatched player, so the count is never below
// the list's length.
func processPlayersResultModel(result workflow.ProcessPlayersResult) *model.ProcessPlayersResultData {
	trulyUnmatched := make([]*model.TrulyUnmatchedPlayer, len(result.TrulyUnmatched))
	for i, p := range result.TrulyUnmatched {
		trulyUnmatched[i] = &model.TrulyUnmatchedPlayer{
			YahooID:     int(p.YahooID),
			FirstName:   p.FirstName,
			LastName:    p.LastName,
			NhlGames:    p.NHLGames,
			NhlPlayerID: int(p.NHLPlayerID),
			NhlName:     p.NHLName,
		}
	}

	return &model.ProcessPlayersResultData{
		TotalPlayers:          result.TotalPlayers,
		ImportedPlayers:       result.ImportedPlayers,
		MatchedWithYahoo:      result.MatchedWithYahoo,
		Downloaded:            result.Downloaded,
		CacheHits:             result.CacheHits,
		Missing:               result.Missing,
		TotalYahooPlayers:     result.TotalYahooPlayers,
		SkippedNonNHL:         result.SkippedNonNHL,
		VerifiedNonNHLThisRun: result.VerifiedNonNHLThisRun,
		TrulyUnmatched:        trulyUnmatched,
		TrulyUnmatchedCount:   max(result.TrulyUnmatchedCount, len(result.TrulyUnmatched)),
		Errors:                result.Errors,
	}
}

func (r *Resolver) fetchPlayerLandings(ctx context.Context, input *model.FetchPlayerLandingsInput) (bool, error) {
	// Convert GraphQL input to workflow input
	workflowInput := &workflow.FetchPlayerLandingsInput{}
	if input != nil {
		workflowInput.BatchSize = input.BatchSize
		workflowInput.Concurrency = input.Concurrency
	}
	return r.executeWorkflow(ctx, workflow.WorkflowIDFetchPlayerLandings, workflow.FetchPlayerLandingsWorkflow, workflowInput)
}

func (r *Resolver) fetchAssets(ctx context.Context, input *model.FetchAssetsInput) (bool, error) {
	workflowInput := &workflow.FetchAssetsInput{}
	if input != nil {
		workflowInput.ClassConcurrency = input.ClassConcurrency
		workflowInput.MaxClassConcurrency = input.MaxClassConcurrency
		workflowInput.RefreshCurrent = input.RefreshCurrent
	}
	return r.executeAssetWorkflow(ctx, shared.WorkflowIDFetchAssets, workflow.FetchAssetsWorkflow, workflowInput)
}

func (r *Resolver) cancelWorkflow(ctx context.Context, workflowID string) (bool, error) {
	if err := r.TemporalClient.CancelWorkflow(ctx, workflowID, ""); err != nil {
		return false, err
	}
	return true, nil
}

// isTerminalFailureStatus reports whether a workflow status is a terminal
// non-success state whose FailureReason should be populated. Completed is a
// success and ContinuedAsNew / Running / Unspecified are not terminal
// failures, so none of them carry a reason.
func isTerminalFailureStatus(s model.TemporalWorkflowStatus) bool {
	switch s {
	case model.TemporalWorkflowStatusFailed,
		model.TemporalWorkflowStatusTimedOut,
		model.TemporalWorkflowStatusTerminated,
		model.TemporalWorkflowStatusCanceled:
		return true
	default:
		return false
	}
}

func (r *Resolver) getWorkflowResult(ctx context.Context, workflowID string) (*model.WorkflowResult, error) {
	desc, err := r.TemporalClient.DescribeWorkflow(ctx, workflowID, "")
	if err != nil {
		return nil, err
	}

	rawStatus := desc.Status
	status, ok := temporalStatusToGQL[rawStatus]
	if !ok {
		// A status Temporal added that this build doesn't know about.
		// Surface it explicitly rather than silently returning the zero
		// enum (which reads as UNSPECIFIED and hides the mismatch).
		return nil, fmt.Errorf("workflow %s has unknown temporal status %v", workflowID, rawStatus)
	}
	result := &model.WorkflowResult{
		Status: status,
	}

	// For every terminal non-success state (Failed, TimedOut, Terminated,
	// Canceled) fetch the run result to extract the failure reason. run.Get
	// returns the terminal error for all of these, not just Failed.
	if isTerminalFailureStatus(status) {
		run := r.TemporalClient.GetWorkflow(ctx, workflowID, "")
		var dummy any
		if err := run.Get(ctx, &dummy); err != nil {
			result.FailureReason = new(err.Error())
		}
	}

	return result, nil
}

func (r *Resolver) queryProgressReport(ctx context.Context, workflowID string) (*model.ProgressReport, error) {
	data, err := cache.LoadProgressReport(ctx, r.RedisClient, workflowID)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return nil, nil
	}

	var progress shared.ProgressReport
	if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&progress); err != nil {
		return nil, err
	}

	result := &model.ProgressReport{
		Total:     progress.Total,
		Completed: progress.Completed,
		Message:   optionalString(progress.Message),
		Groups:    make([]*model.ProgressGroup, 0, len(progress.Groups)),
	}

	// Collect bars that have child workflows to query
	var childQueries []childQuery

	for _, g := range progress.Groups {
		// Only include groups that have started (completed or in-progress)
		if g.StartedAt == 0 {
			continue
		}

		groupIdx := len(result.Groups)
		bars := make([]*model.ProgressBar, len(g.Bars))
		for j, b := range g.Bars {
			bars[j] = &model.ProgressBar{
				Label:   optionalString(b.Label),
				Current: b.Current,
				Total:   b.Total,
				Started: b.Started,
			}
			// Queue all bars with child workflows — started state will be
			// inferred from Redis child progress in mergeChildWorkflowProgress.
			if b.ProgressSourceKey != "" {
				childQueries = append(childQueries, childQuery{
					groupIdx:   groupIdx,
					barIdx:     j,
					workflowID: b.ProgressSourceKey,
					mirror:     b.MirrorSourceBar,
					sourceBar:  b.ProgressSourceBar,
				})
			}
		}
		result.Groups = append(result.Groups, &model.ProgressGroup{
			Header:       g.Header,
			CompletedMsg: g.CompletedMsg,
			Bars:         bars,
			StartedAt:    g.StartedAt,
			CompletedAt:  g.CompletedAt,
		})
	}

	// Merge live child progress from Redis
	if len(childQueries) > 0 {
		r.mergeChildWorkflowProgress(ctx, result, childQueries)
	}

	return result, nil
}

// mergeChildWorkflowProgress reads child workflow ProgressReports from Redis
// and merges them into the parent bars that point at them: a bar with a
// source bar index mirrors that one child bar (Current and Total), any other
// bar takes the sum of every child bar's Current, capped at its own Total.
// This is exactly-once safe because ProgressReports are saved via local activities
// (workflow-side), not from retryable activities.
func (r *Resolver) mergeChildWorkflowProgress(ctx context.Context, report *model.ProgressReport, queries []childQuery) {
	if len(queries) == 0 {
		return
	}

	var workflowIDs []string
	queryMap := make(map[string][]childQuery)
	for _, q := range queries {
		if _, exists := queryMap[q.workflowID]; !exists {
			workflowIDs = append(workflowIDs, q.workflowID)
		}
		queryMap[q.workflowID] = append(queryMap[q.workflowID], q)
	}

	reportMap, err := cache.LoadProgressReportBatch(ctx, r.RedisClient, workflowIDs)
	if err != nil {
		return // Gracefully degrade - show parent-only progress
	}

	for workflowID, data := range reportMap {
		var childReport shared.ProgressReport
		if err := gob.NewDecoder(bytes.NewReader(data)).Decode(&childReport); err != nil {
			continue
		}
		// Child workflows may have multiple groups (e.g., days + playoffs).
		if len(childReport.Groups) == 0 {
			continue
		}
		childBars := flattenProgressBars(childReport)
		childCurrent := 0
		for _, b := range childBars {
			childCurrent += b.Current
		}

		for _, q := range queryMap[workflowID] {
			bar := report.Groups[q.groupIdx].Bars[q.barIdx]
			bar.Started = true
			if q.mirror {
				mirrorChildBar(report, bar, childBars, q.sourceBar)
				continue
			}
			current := min(childCurrent, bar.Total) // Safety cap
			if current > bar.Current {
				diff := current - bar.Current
				bar.Current = current
				report.Completed += diff
			}
		}
	}
}

// flattenProgressBars lists a report's bars across its groups, in order: the
// indexing ProgressBar.ProgressSourceBar uses.
func flattenProgressBars(report shared.ProgressReport) []shared.ProgressBar {
	var bars []shared.ProgressBar
	for _, g := range report.Groups {
		bars = append(bars, g.Bars...)
	}
	return bars
}

// mirrorChildBar copies one child bar's Current and Total into a parent bar
// whose Total was only an estimate, keeping the report's Total and Completed
// in step. A bar the parent already completed is final and stays as saved;
// an out-of-range index leaves the bar untouched.
func mirrorChildBar(report *model.ProgressReport, bar *model.ProgressBar, childBars []shared.ProgressBar, sourceBar int) {
	if sourceBar < 0 || sourceBar >= len(childBars) {
		return
	}
	if bar.Total > 0 && bar.Current >= bar.Total {
		return
	}
	child := childBars[sourceBar]
	current := min(child.Current, child.Total)
	report.Total += child.Total - bar.Total
	report.Completed += current - bar.Current
	bar.Total = child.Total
	bar.Current = current
}

// childQuery identifies a bar that needs its child workflow queried for progress.
type childQuery struct {
	groupIdx   int
	barIdx     int
	workflowID string
	// mirror selects the child bar at sourceBar instead of summing every
	// child bar.
	mirror    bool
	sourceBar int
}

func (r *Resolver) yahooTokenStatus(ctx context.Context) (*model.YahooTokenStatus, error) {
	valid, err := cache.HasUsableToken(ctx, r.RedisClient, config.DefaultUser)
	if err != nil {
		return nil, err
	}
	loginURL := "/yahoo/login"
	if r.PublicURL != "" {
		loginURL = r.PublicURL + loginURL
	}
	return &model.YahooTokenStatus{
		Valid:    valid,
		LoginURL: loginURL,
	}, nil
}

// Maurice resolver methods

var errMauriceNotConfigured = errors.New("maurice AI chat is not configured")

// scopedMaurice returns the Maurice service and the ID of the PuckDB user
// behind the request; every Maurice operation is scoped by that user.
func (r *Resolver) scopedMaurice(ctx context.Context) (maurice.Service, string, error) {
	if r.MauriceService == nil {
		return nil, "", errMauriceNotConfigured
	}
	user, err := appuser.Current(ctx)
	if err != nil {
		return nil, "", err
	}
	return r.MauriceService, user.ID, nil
}

func (r *Resolver) mauriceChat(ctx context.Context, conversationID *string, message string, idempotencyKey *string) (*model.MauriceChatResponse, error) {
	svc, userID, err := r.scopedMaurice(ctx)
	if err != nil {
		return nil, err
	}
	req := maurice.ChatRequest{UserID: userID, ConversationID: conversationID, Message: message}
	if idempotencyKey != nil {
		req.IdempotencyKey = *idempotencyKey
	}
	resp, err := svc.Chat(ctx, req)
	if err != nil {
		return nil, err
	}
	toolsUsed := resp.ToolsUsed
	if toolsUsed == nil {
		toolsUsed = []string{}
	}
	warnings := resp.Warnings
	if warnings == nil {
		warnings = []string{}
	}
	return &model.MauriceChatResponse{
		ConversationID: resp.ConversationID,
		MessageID:      resp.MessageID,
		Content:        resp.Content,
		ToolsUsed:      toolsUsed,
		Warnings:       warnings,
	}, nil
}

func (r *Resolver) mauriceDeleteConversation(ctx context.Context, id string) (bool, error) {
	svc, userID, err := r.scopedMaurice(ctx)
	if err != nil {
		return false, err
	}
	if err := svc.DeleteConversation(ctx, userID, id); err != nil {
		return false, err
	}
	return true, nil
}

func (r *Resolver) mauriceConversations(ctx context.Context, limit *int) ([]*model.MauriceConversation, error) {
	svc, userID, err := r.scopedMaurice(ctx)
	if err != nil {
		return nil, err
	}
	lim := 20
	if limit != nil && *limit > 0 {
		lim = *limit
	}
	convs, err := svc.ListConversations(ctx, userID, lim)
	if err != nil {
		return nil, err
	}
	result := make([]*model.MauriceConversation, len(convs))
	for i, c := range convs {
		result[i] = &model.MauriceConversation{
			ID:        c.ID,
			Title:     c.Title,
			CreatedAt: c.CreatedAt,
			UpdatedAt: c.UpdatedAt,
		}
	}
	return result, nil
}

func (r *Resolver) mauriceConversation(ctx context.Context, id string) (*model.MauriceConversationDetail, error) {
	svc, userID, err := r.scopedMaurice(ctx)
	if err != nil {
		return nil, err
	}
	conv, msgs, err := svc.GetConversation(ctx, userID, id)
	if err != nil {
		return nil, err
	}
	gqlMsgs := make([]*model.MauriceMessage, len(msgs))
	for i, m := range msgs {
		toolsUsed := make([]string, len(m.ToolCalls))
		for j, tc := range m.ToolCalls {
			toolsUsed[j] = tc.Function.Name
		}
		gqlMsgs[i] = &model.MauriceMessage{
			ID:        m.ID,
			Role:      m.Role,
			Content:   m.Content,
			ToolsUsed: toolsUsed,
			CreatedAt: m.CreatedAt,
		}
	}
	return &model.MauriceConversationDetail{
		Conversation: &model.MauriceConversation{
			ID:        conv.ID,
			Title:     conv.Title,
			CreatedAt: conv.CreatedAt,
			UpdatedAt: conv.UpdatedAt,
		},
		Messages: gqlMsgs,
	}, nil
}
