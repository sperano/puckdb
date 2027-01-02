package maurice

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// pgUniqueViolation is the SQLSTATE of a unique constraint violation.
const pgUniqueViolation = "23505"

// errTurnRaced reports that a concurrent request committed a turn first: the
// insert hit the partial unique index on running turns or the (user_id,
// idempotency_key) constraint.
var errTurnRaced = errors.New("a concurrent request began a turn first")

// BeginTurn opens a turn in one short transaction; no transaction stays open
// across model calls. The conversation row is locked so turn starts on one
// conversation serialize; the partial unique index on running turns and the
// (user_id, idempotency_key) constraint back that up. A violation of either
// means another request committed its turn first, so BeginTurn looks once
// more in a new transaction: a request racing its own retry finds the
// winner's turn under the key (a replay), any other gets ErrTurnInProgress.
func (db *pgDB) BeginTurn(ctx context.Context, params BeginTurnParams) (*TurnStart, error) {
	user, err := parseUUID(params.UserID)
	if err != nil {
		return nil, err
	}
	start, err := db.beginTurnTx(ctx, user, params)
	if errors.Is(err, errTurnRaced) {
		start, err = db.beginTurnTx(ctx, user, params)
	}
	if errors.Is(err, errTurnRaced) {
		return nil, ErrTurnInProgress
	}
	if err != nil {
		return nil, err
	}
	return start, nil
}

func (db *pgDB) beginTurnTx(ctx context.Context, user pgtype.UUID, params BeginTurnParams) (*TurnStart, error) {
	var start *TurnStart
	err := db.inTx(ctx, func(q *sqlcdb.Queries) error {
		var err error
		start, err = db.beginTurn(ctx, q, user, params)
		return err
	})
	if err != nil {
		return nil, err
	}
	return start, nil
}

func (db *pgDB) beginTurn(ctx context.Context, q *sqlcdb.Queries, user pgtype.UUID, params BeginTurnParams) (*TurnStart, error) {
	existing, err := q.GetTurnByKey(ctx, sqlcdb.GetTurnByKeyParams{
		UserID: user, IdempotencyKey: params.IdempotencyKey, StaleSeconds: staleCutoffSeconds(params),
	})
	switch {
	case err == nil:
		return replayPgTurn(ctx, q, params, existing)
	case !errors.Is(err, pgx.ErrNoRows):
		return nil, fmt.Errorf("look up idempotency key: %w", err)
	case params.ReplayOnly:
		return nil, ErrNoTurnUnderKey
	}

	start := &TurnStart{ConversationID: params.ConversationID}
	conv, err := lockOrCreateConversation(ctx, q, user, params)
	if err != nil {
		return nil, err
	}
	start.NewConversation = params.ConversationID == ""
	start.ConversationID = uuidToString(conv)

	if err := q.AbandonStaleTurns(ctx, sqlcdb.AbandonStaleTurnsParams{
		ConversationID: conv, StaleSeconds: staleCutoffSeconds(params),
	}); err != nil {
		return nil, fmt.Errorf("abandon stale turns: %w", err)
	}
	turn, err := q.InsertTurn(ctx, sqlcdb.InsertTurnParams{
		ConversationID: conv, UserID: user, IdempotencyKey: params.IdempotencyKey, RequestHash: params.RequestHash,
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
		return nil, errTurnRaced
	}
	if err != nil {
		return nil, fmt.Errorf("insert turn: %w", err)
	}
	start.TurnID = uuidToString(turn.ID)
	start.TurnNumber = int(turn.TurnNumber)
	return start, nil
}

func lockOrCreateConversation(ctx context.Context, q *sqlcdb.Queries, user pgtype.UUID, params BeginTurnParams) (pgtype.UUID, error) {
	id := params.ConversationID
	if id == "" {
		row, err := q.CreateConversation(ctx, sqlcdb.CreateConversationParams{
			UserID: user, Title: optionalText(params.Title),
		})
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("create conversation: %w", err)
		}
		return row.ID, nil
	}
	_, conv, err := parseOwned(uuidToString(user), id)
	if err != nil {
		return pgtype.UUID{}, err
	}
	locked, err := q.LockConversation(ctx, sqlcdb.LockConversationParams{ID: conv, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrConversationNotFound
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("lock conversation: %w", err)
	}
	return locked, nil
}

func replayPgTurn(ctx context.Context, q *sqlcdb.Queries, params BeginTurnParams, row sqlcdb.GetTurnByKeyRow) (*TurnStart, error) {
	turn := storedTurn{
		ID: uuidToString(row.ID), ConversationID: uuidToString(row.ConversationID),
		RequestHash: row.RequestHash, Status: TurnStatus(row.Status),
		ErrorClass: ErrorClass(row.ErrorClass.String), Stale: row.Stale,
		ConversationDeleted: row.ConversationDeleted,
	}
	if err := json.Unmarshal(row.Warnings, &turn.Warnings); err != nil {
		return nil, fmt.Errorf("decode turn warnings: %w", err)
	}
	abandon, err := checkKeyReuse(params, turn)
	if err != nil {
		return nil, err
	}
	if abandon {
		if err := q.AbandonTurn(ctx, row.ID); err != nil {
			return nil, fmt.Errorf("abandon turn: %w", err)
		}
		return abandonedReplay(turn), nil
	}
	start := &TurnStart{
		TurnID: turn.ID, ConversationID: turn.ConversationID, TurnNumber: int(row.TurnNumber),
		Replay: &TurnReplay{Status: turn.Status, ErrorClass: turn.ErrorClass, Warnings: turn.Warnings},
	}
	if turn.Status != TurnSucceeded {
		return start, nil
	}
	if err := loadPgAnswer(ctx, q, row.ID, start.Replay); err != nil {
		return nil, err
	}
	return start, nil
}

// loadPgAnswer fills a succeeded turn's final answer and tool names.
func loadPgAnswer(ctx context.Context, q *sqlcdb.Queries, turnID pgtype.UUID, replay *TurnReplay) error {
	final, err := q.GetTurnFinalMessage(ctx, turnID)
	if err != nil {
		return fmt.Errorf("load replayed answer: %w", err)
	}
	replay.MessageID, replay.Content = uuidToString(final.ID), final.Content
	replay.ToolsUsed, err = pgTurnToolNames(ctx, q, turnID)
	return err
}

// GetTurn reads one of userID's turns. A malformed ID is not found: it can
// name no turn.
func (db *pgDB) GetTurn(ctx context.Context, userID, turnID string, staleAfter time.Duration) (*Turn, error) {
	user, err := parseUUID(userID)
	if err != nil {
		return nil, err
	}
	id, err := parseUUID(turnID)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrTurnNotFound, err)
	}
	row, err := db.q.GetOwnedTurn(ctx, sqlcdb.GetOwnedTurnParams{
		ID: id, UserID: user, StaleSeconds: staleAfter.Seconds(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrTurnNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get turn: %w", err)
	}
	stored := storedTurn{Status: TurnStatus(row.Status), ErrorClass: ErrorClass(row.ErrorClass.String), Stale: row.Stale}
	turn := &Turn{
		ID: uuidToString(row.ID), ConversationID: uuidToString(row.ConversationID),
		SurveyOffered: row.SurveyOffered, SurveyRating: SurveyRating(row.SurveyRating.String),
	}
	turn.Status, turn.ErrorClass = readStatus(stored)
	if err := json.Unmarshal(row.Warnings, &turn.Warnings); err != nil {
		return nil, fmt.Errorf("decode turn warnings: %w", err)
	}
	if turn.Status != TurnSucceeded {
		if err := json.Unmarshal(row.ToolNames, &turn.ToolsUsed); err != nil {
			return nil, fmt.Errorf("decode turn tool names: %w", err)
		}
		return turn, nil
	}
	if err := loadPgAnswer(ctx, db.q, row.ID, &turn.TurnReplay); err != nil {
		return nil, err
	}
	return turn, nil
}

// AppendTurnToolName records a tool call of a running turn as it starts. A
// malformed ID names no turn.
func (db *pgDB) AppendTurnToolName(ctx context.Context, turnID, name string) error {
	id, err := parseUUID(turnID)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrTurnNotRunning, err)
	}
	n, err := db.q.AppendTurnToolName(ctx, sqlcdb.AppendTurnToolNameParams{ID: id, ToolName: name})
	if err != nil {
		return fmt.Errorf("append turn tool name: %w", err)
	}
	if n == 0 {
		return ErrTurnNotRunning
	}
	return nil
}

func pgTurnToolNames(ctx context.Context, q *sqlcdb.Queries, turnID pgtype.UUID) ([]string, error) {
	names, err := q.GetTurnToolNames(ctx, turnID)
	if err != nil {
		return nil, fmt.Errorf("load replayed tool calls: %w", err)
	}
	return names, nil
}

// FinishTurn commits the turn's terminal status, messages, LLM calls, call
// input links and tool calls in one transaction. Only a succeeded turn bumps
// the conversation's activity timestamp. It locks the conversation before
// the turn row, in BeginTurn's order: the other way round, a BeginTurn
// holding the conversation and waiting on this turn's running-index entry
// deadlocks with the commit's message inserts.
func (db *pgDB) FinishTurn(ctx context.Context, record TurnRecord) ([]string, error) {
	turnID, err := parseUUID(record.TurnID)
	if err != nil {
		return nil, err
	}
	var ids []pgtype.UUID
	err = db.inTx(ctx, func(q *sqlcdb.Queries) error {
		warnings, err := json.Marshal(record.Warnings)
		if err != nil {
			return fmt.Errorf("marshal turn warnings: %w", err)
		}
		_, err = q.LockTurnConversation(ctx, turnID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTurnNotRunning
		}
		if err != nil {
			return fmt.Errorf("lock turn conversation: %w", err)
		}
		conv, err := q.CompleteTurn(ctx, sqlcdb.CompleteTurnParams{
			ID: turnID, Status: string(record.Status), ErrorClass: optionalText(string(record.ErrorClass)), Warnings: warnings,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrTurnNotRunning
		}
		if err != nil {
			return fmt.Errorf("complete turn: %w", err)
		}
		if ids, err = insertTurnMessages(ctx, q, conv, turnID, record.Messages); err != nil {
			return err
		}
		if record.Status == TurnSucceeded {
			if err := q.TouchConversation(ctx, conv); err != nil {
				return fmt.Errorf("touch conversation: %w", err)
			}
			if err := offerPgSurvey(ctx, q, turnID); err != nil {
				return err
			}
		}
		var toolLinks []storedToolLink
		for i, call := range record.Calls {
			call.OutputMessageIndex = resolveOutputMessageIndex(call, record.Messages)
			links, callErr := insertLLMCall(ctx, q, conv, turnID, call, ids)
			if callErr != nil {
				return fmt.Errorf("llm call %d: %w", i, callErr)
			}
			toolLinks = append(toolLinks, links...)
		}
		missingLinks, err := insertMissingTranscriptToolCalls(ctx, q, turnID, record.Messages, ids, toolLinks)
		if err != nil {
			return err
		}
		toolLinks = append(toolLinks, missingLinks...)
		if err := linkToolResultMessages(ctx, q, record.Messages, ids, toolLinks); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	result := make([]string, len(ids))
	for i, id := range ids {
		result[i] = uuidToString(id)
	}
	return result, nil
}

func insertTurnMessages(ctx context.Context, q *sqlcdb.Queries, conv, turnID pgtype.UUID, msgs []TurnMessage) ([]pgtype.UUID, error) {
	base := time.Now().UTC()
	ids := make([]pgtype.UUID, len(msgs))
	for i, m := range msgs {
		createdAt := base.Add(time.Duration(i) * createdAtStep)
		if !m.CreatedAt.IsZero() {
			createdAt = m.CreatedAt.UTC()
		}
		params := sqlcdb.CreateMessageParams{
			ConversationID: conv,
			TurnID:         turnID,
			MessageNumber:  int32(i),
			Role:           sqlcdb.ChatRole(m.Role),
			Content:        m.Content,
			CreatedAt:      timestamptz(createdAt),
		}
		row, err := q.CreateMessage(ctx, params)
		if err != nil {
			return nil, fmt.Errorf("insert message %d: %w", i, err)
		}
		ids[i] = row.ID
	}
	return ids, nil
}

type storedToolLink struct {
	id                 int64
	providerID         string
	outputMessageIndex int
	sequence           int
}

func resolveOutputMessageIndex(call LLMCallRecord, messages []TurnMessage) int {
	if len(call.ToolCalls) == 0 {
		return -1
	}
	if call.OutputMessageIndex >= 0 && call.OutputMessageIndex < len(messages) &&
		messageMatchesToolCalls(messages[call.OutputMessageIndex], call.ToolCalls) {
		return call.OutputMessageIndex
	}
	for i, message := range messages {
		if messageMatchesToolCalls(message, call.ToolCalls) {
			return i
		}
	}
	return -1
}

func messageMatchesToolCalls(message TurnMessage, calls []ToolCallRecord) bool {
	if len(message.ToolCalls) != len(calls) {
		return false
	}
	for i := range calls {
		if message.ToolCalls[i].ID != calls[i].ProviderToolCallID ||
			message.ToolCalls[i].Function.Name != calls[i].Name ||
			message.ToolCalls[i].Function.Arguments != calls[i].ArgumentsRaw {
			return false
		}
	}
	return true
}

func insertMissingTranscriptToolCalls(
	ctx context.Context,
	q *sqlcdb.Queries,
	turnID pgtype.UUID,
	messages []TurnMessage,
	messageIDs []pgtype.UUID,
	existing []storedToolLink,
) ([]storedToolLink, error) {
	var inserted []storedToolLink
	for messageIndex, message := range messages {
		for sequence, call := range message.ToolCalls {
			if hasStoredToolLink(existing, messageIndex, sequence) {
				continue
			}
			id, err := q.InsertTranscriptToolCall(ctx, sqlcdb.InsertTranscriptToolCallParams{
				TurnID: turnID, MessageID: messageIDs[messageIndex], SequenceNumber: int32(sequence),
				ProviderToolCallID: optionalText(call.ID), ToolType: defaultToolType(call.Type),
				ToolName: call.Function.Name, ArgumentsRaw: call.Function.Arguments,
			})
			if err != nil {
				return nil, fmt.Errorf("message %d: insert transcript tool call %d: %w", messageIndex, sequence, err)
			}
			inserted = append(inserted, storedToolLink{
				id: id, providerID: call.ID, outputMessageIndex: messageIndex, sequence: sequence,
			})
		}
	}
	return inserted, nil
}

func hasStoredToolLink(links []storedToolLink, messageIndex, sequence int) bool {
	for _, link := range links {
		if link.outputMessageIndex == messageIndex && link.sequence == sequence {
			return true
		}
	}
	return false
}

func linkToolResultMessages(
	ctx context.Context,
	q *sqlcdb.Queries,
	messages []TurnMessage,
	messageIDs []pgtype.UUID,
	links []storedToolLink,
) error {
	for messageIndex, message := range messages {
		if message.ToolCallID == "" {
			continue
		}
		link, ok := precedingToolLink(links, message.ToolCallID, messageIndex)
		if !ok {
			return fmt.Errorf("message %d: tool result %q has no preceding call", messageIndex, message.ToolCallID)
		}
		if err := q.LinkMessageResultToolCall(ctx, sqlcdb.LinkMessageResultToolCallParams{
			ID: messageIDs[messageIndex], ResultToolCallID: pgtype.Int8{Int64: link.id, Valid: true},
		}); err != nil {
			return fmt.Errorf("message %d: link tool result: %w", messageIndex, err)
		}
	}
	return nil
}

func precedingToolLink(links []storedToolLink, providerID string, messageIndex int) (storedToolLink, bool) {
	var found storedToolLink
	ok := false
	for _, link := range links {
		if link.providerID == providerID && link.outputMessageIndex < messageIndex &&
			(!ok || link.outputMessageIndex > found.outputMessageIndex) {
			found, ok = link, true
		}
	}
	return found, ok
}

// RecordTitle stores the title-generation call (its tokens count toward the
// conversation owner's usage) and sets the title in one transaction.
func (db *pgDB) RecordTitle(ctx context.Context, record TitleRecord) error {
	user, conv, err := parseOwned(record.UserID, record.ConversationID)
	if err != nil {
		return err
	}
	return db.inTx(ctx, func(q *sqlcdb.Queries) error {
		// The call is recorded even if the owner deleted the conversation
		// meanwhile; only the title update skips a deleted conversation.
		_, err := q.LockOwnedConversation(ctx, sqlcdb.LockOwnedConversationParams{ID: conv, UserID: user})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConversationNotFound
		}
		if err != nil {
			return fmt.Errorf("lock conversation: %w", err)
		}
		if _, err := insertLLMCall(ctx, q, conv, pgtype.UUID{}, record.Call, nil); err != nil {
			return fmt.Errorf("title call: %w", err)
		}
		if record.Title == "" {
			return nil
		}
		return q.UpdateConversationTitle(ctx, sqlcdb.UpdateConversationTitleParams{
			ID: conv, UserID: user, Title: pgtype.Text{String: record.Title, Valid: true},
		})
	})
}

// inTx runs fn inside one transaction and commits when it returns nil.
func (db *pgDB) inTx(ctx context.Context, fn func(q *sqlcdb.Queries) error) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin tx: %w", err)
	}
	// Rollback is a safe no-op after a successful Commit (documented in pgx).
	defer func() { _ = tx.Rollback(ctx) }()
	if err := fn(db.q.WithTx(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit tx: %w", err)
	}
	return nil
}
