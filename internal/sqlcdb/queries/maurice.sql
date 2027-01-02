-- Every conversation query is scoped by its owner: knowing a conversation
-- UUID is not authorization. A conversation with deleted_at set is gone for
-- its owner, but its rows are kept (prompts and usage are kept forever).

-- name: CreateConversation :one
INSERT INTO maurice_conversations (user_id, title)
VALUES ($1, sqlc.narg('title'))
RETURNING id, title, created_at, updated_at;

-- name: GetConversation :one
SELECT id, title, created_at, updated_at
FROM maurice_conversations
WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL;

-- name: LockConversation :one
-- Serializes turn starts on one conversation for the rest of the transaction.
SELECT id
FROM maurice_conversations
WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL
FOR UPDATE;

-- name: LockOwnedConversation :one
-- Ownership check that also matches a deleted conversation, for usage that
-- must be recorded even after the owner deleted it (title generation).
SELECT id
FROM maurice_conversations
WHERE id = $1 AND user_id = $2
FOR UPDATE;

-- name: UpdateConversationTitle :exec
UPDATE maurice_conversations
SET title = $3, updated_at = NOW()
WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL;

-- name: ListConversations :many
SELECT id, title, created_at, updated_at
FROM maurice_conversations
WHERE user_id = $1 AND deleted_at IS NULL
ORDER BY updated_at DESC
LIMIT $2;

-- name: DeleteConversation :execrows
-- Hides the conversation; nothing is removed.
UPDATE maurice_conversations
SET deleted_at = clock_timestamp()
WHERE id = $1 AND user_id = $2 AND deleted_at IS NULL;

-- name: TouchConversation :exec
-- Bumps the conversation's activity timestamp. Runs in the same transaction
-- as the message inserts so ListConversations (ORDER BY updated_at DESC)
-- only surfaces a conversation once its turn committed. clock_timestamp()
-- rather than NOW(): NOW() is the transaction START time, which would put
-- updated_at before the messages stamped during the transaction and order
-- overlapping turns by begin time instead of by when they actually landed.
UPDATE maurice_conversations
SET updated_at = clock_timestamp()
WHERE id = $1;

-- name: CreateMessage :one
-- created_at is supplied explicitly rather than left to DEFAULT NOW(): NOW()
-- is the transaction start time, so every message of a turn inserted in one
-- transaction would share it. The caller stamps a strictly increasing value.
INSERT INTO maurice_messages (conversation_id, turn_id, message_number, role, content, created_at)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, conversation_id, role, content, created_at;

-- name: GetTranscript :many
-- The replayable transcript: messages of succeeded turns only. Messages of
-- failed or cancelled turns are kept as exact provider prompts but must never
-- be replayed as history.
SELECT m.id, m.conversation_id, m.role, m.content,
       result_call.provider_tool_call_id AS tool_call_id, m.created_at
FROM maurice_messages m
JOIN maurice_turns t ON t.id = m.turn_id
JOIN maurice_conversations c ON c.id = m.conversation_id
LEFT JOIN maurice_tool_calls result_call ON result_call.id = m.result_tool_call_id
WHERE m.conversation_id = $1 AND c.user_id = $2 AND c.deleted_at IS NULL AND t.status = 'succeeded'
ORDER BY t.turn_number, m.message_number;

-- name: GetTranscriptToolCalls :many
SELECT tool_call.message_id, tool_call.provider_tool_call_id, tool_call.tool_type,
       tool_call.tool_name, tool_call.arguments_raw
FROM maurice_tool_calls tool_call
JOIN maurice_messages message ON message.id = tool_call.message_id
JOIN maurice_turns turn_row ON turn_row.id = message.turn_id
JOIN maurice_conversations conversation ON conversation.id = message.conversation_id
WHERE message.conversation_id = $1
  AND conversation.user_id = $2
  AND conversation.deleted_at IS NULL
  AND turn_row.status = 'succeeded'
ORDER BY turn_row.turn_number, message.message_number, tool_call.sequence_number;

-- name: GetTurnByKey :one
SELECT t.id, t.conversation_id, t.turn_number, t.request_hash, t.status, t.error_class, t.warnings,
       (t.status = 'running' AND t.started_at < clock_timestamp() - make_interval(secs => sqlc.arg(stale_seconds)::double precision))::boolean AS stale,
       (c.deleted_at IS NOT NULL)::boolean AS conversation_deleted
FROM maurice_turns t
JOIN maurice_conversations c ON c.id = t.conversation_id
WHERE t.user_id = $1 AND t.idempotency_key = $2;

-- name: GetOwnedTurn :one
-- A turn of a deleted conversation is hidden from its owner, like the
-- conversation.
SELECT t.id, t.conversation_id, t.status, t.error_class, t.warnings, t.tool_names,
       (t.status = 'running' AND t.started_at < clock_timestamp() - make_interval(secs => sqlc.arg(stale_seconds)::double precision))::boolean AS stale,
       (t.survey_offered_at IS NOT NULL)::boolean AS survey_offered,
       r.rating AS survey_rating
FROM maurice_turns t
JOIN maurice_conversations c ON c.id = t.conversation_id
LEFT JOIN maurice_survey_responses r ON r.turn_id = t.id
WHERE t.id = $1 AND t.user_id = $2 AND c.deleted_at IS NULL;

-- name: AbandonTurn :exec
UPDATE maurice_turns
SET status = 'failed', error_class = 'abandoned', completed_at = clock_timestamp()
WHERE id = $1 AND status = 'running';

-- name: AbandonStaleTurns :exec
-- A running turn older than the stale cutoff belongs to a request that died
-- without finishing it; failing it frees the conversation.
UPDATE maurice_turns
SET status = 'failed', error_class = 'abandoned', completed_at = clock_timestamp()
WHERE conversation_id = $1 AND status = 'running'
  AND started_at < clock_timestamp() - make_interval(secs => sqlc.arg(stale_seconds)::double precision);

-- name: InsertTurn :one
INSERT INTO maurice_turns (conversation_id, user_id, turn_number, idempotency_key, request_hash)
VALUES ($1, $2,
        (SELECT COALESCE(MAX(turn_number) + 1, 0) FROM maurice_turns WHERE conversation_id = $1),
        $3, $4)
RETURNING id, turn_number;

-- name: LockTurnConversation :one
-- Locks a turn's conversation row, not the turn row, so FinishTurn takes the
-- conversation lock before the turn's, in BeginTurn's order.
SELECT c.id
FROM maurice_conversations c
JOIN maurice_turns t ON t.conversation_id = c.id
WHERE t.id = $1
FOR UPDATE OF c;

-- name: CompleteTurn :one
UPDATE maurice_turns
SET status = $2, error_class = $3, warnings = $4, completed_at = clock_timestamp()
WHERE id = $1 AND status = 'running'
RETURNING conversation_id;

-- name: AppendTurnToolName :execrows
-- Records a tool call as it starts; a turn no longer running is left as it
-- is.
UPDATE maurice_turns
SET tool_names = tool_names || jsonb_build_array(sqlc.arg(tool_name)::text)
WHERE id = $1 AND status = 'running';

-- name: GetTurnFinalMessage :one
SELECT id, content
FROM maurice_messages
WHERE turn_id = $1
ORDER BY message_number DESC
LIMIT 1;

-- name: GetTurnToolNames :many
SELECT tool_name
FROM maurice_tool_calls tool_call
JOIN maurice_messages message ON message.id = tool_call.message_id
WHERE tool_call.turn_id = $1
ORDER BY message.message_number, tool_call.sequence_number;

-- name: InsertLLMCall :one
INSERT INTO maurice_llm_calls (
    turn_id, conversation_id, call_kind, round_number, provider_request_id, provider, model,
    status, finish_reason, started_at, completed_at, input_tokens, output_tokens,
    cache_creation_input_tokens, cache_read_input_tokens, error_class, system_prompt,
    instruction, tool_definitions
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19
)
RETURNING id;

-- name: InsertLLMCallMessages :exec
INSERT INTO maurice_llm_call_messages (llm_call_id, input_number, message_id)
-- Both arrays have one entry per input; set-returning functions in the select
-- list advance in lockstep.
SELECT sqlc.arg(llm_call_id)::bigint,
       unnest(sqlc.arg(input_numbers)::integer[]),
       unnest(sqlc.arg(message_ids)::uuid[]);

-- name: InsertToolCall :one
INSERT INTO maurice_tool_calls (
    turn_id, llm_call_id, message_id, sequence_number, provider_tool_call_id,
    tool_type, tool_name, arguments, arguments_raw, result, status, started_at, completed_at
) VALUES (
    sqlc.arg(turn_id), sqlc.arg(llm_call_id), sqlc.arg(message_id),
    sqlc.arg(sequence_number), sqlc.arg(provider_tool_call_id), sqlc.arg(tool_type),
    sqlc.arg(tool_name),
    -- OFFSET 0 keeps PostgreSQL from evaluating the cast before the validity filter.
    (SELECT valid.raw::jsonb
     FROM (SELECT sqlc.arg(arguments_raw)::text AS raw
           WHERE pg_input_is_valid(sqlc.arg(arguments_raw)::text, 'jsonb')
           OFFSET 0) valid),
    sqlc.arg(arguments_raw), sqlc.arg(result), sqlc.arg(status),
    sqlc.arg(started_at), sqlc.arg(completed_at)
)
RETURNING id;

-- name: InsertTranscriptToolCall :one
INSERT INTO maurice_tool_calls (
    turn_id, message_id, sequence_number, provider_tool_call_id, tool_type,
    tool_name, arguments, arguments_raw
) VALUES (
    sqlc.arg(turn_id), sqlc.arg(message_id), sqlc.arg(sequence_number),
    sqlc.arg(provider_tool_call_id), sqlc.arg(tool_type), sqlc.arg(tool_name),
    -- OFFSET 0 keeps PostgreSQL from evaluating the cast before the validity filter.
    (SELECT valid.raw::jsonb
     FROM (SELECT sqlc.arg(arguments_raw)::text AS raw
           WHERE pg_input_is_valid(sqlc.arg(arguments_raw)::text, 'jsonb')
           OFFSET 0) valid),
    sqlc.arg(arguments_raw)
)
RETURNING id;

-- name: LinkMessageResultToolCall :exec
UPDATE maurice_messages
SET result_tool_call_id = $2
WHERE id = $1;

-- name: LockTurnUserSurveys :exec
-- Serializes the survey offers of the turn's user (released at commit), so
-- two of the user's turns finishing at once in different conversations
-- cannot both pass the cooldown.
SELECT pg_advisory_xact_lock(hashtextextended('maurice_survey:' || t.user_id::text, 0))
FROM maurice_turns t
WHERE t.id = $1;

-- name: OfferTurnSurvey :execrows
-- Offers a survey on a just-succeeded turn (internal/maurice/survey.go): the
-- conversation has at least min_turns succeeded turns, this one included,
-- and no survey yet, and the user was offered none in the last
-- cooldown_seconds.
UPDATE maurice_turns t
SET survey_offered_at = clock_timestamp()
WHERE t.id = sqlc.arg(id) AND t.status = 'succeeded' AND t.survey_offered_at IS NULL
  AND (SELECT count(*) FROM maurice_turns s
       WHERE s.conversation_id = t.conversation_id AND s.status = 'succeeded') >= sqlc.arg(min_turns)::bigint
  AND NOT EXISTS (SELECT 1 FROM maurice_turns o
                  WHERE o.conversation_id = t.conversation_id AND o.survey_offered_at IS NOT NULL)
  AND NOT EXISTS (SELECT 1 FROM maurice_turns o
                  WHERE o.user_id = t.user_id AND o.survey_offered_at IS NOT NULL
                    AND o.survey_offered_at > clock_timestamp() - make_interval(secs => sqlc.arg(cooldown_seconds)::double precision));

-- name: InsertSurveyResponse :execrows
-- Records the answer to a survey offered on one of user_id's turns; a turn
-- not offered one, another user's, one of a deleted conversation or one
-- already answered inserts nothing (GetTurnSurveyState tells which).
INSERT INTO maurice_survey_responses (turn_id, conversation_id, user_id, rating)
SELECT t.id, t.conversation_id, t.user_id, sqlc.arg(rating)::text
FROM maurice_turns t
JOIN maurice_conversations c ON c.id = t.conversation_id
WHERE t.id = sqlc.arg(id) AND t.user_id = sqlc.arg(user_id) AND c.deleted_at IS NULL
  AND t.survey_offered_at IS NOT NULL
ON CONFLICT (turn_id) DO NOTHING;

-- name: GetTurnSurveyState :one
SELECT (t.survey_offered_at IS NOT NULL)::boolean AS offered,
       EXISTS (SELECT 1 FROM maurice_survey_responses r WHERE r.turn_id = t.id)::boolean AS answered
FROM maurice_turns t
JOIN maurice_conversations c ON c.id = t.conversation_id
WHERE t.id = $1 AND t.user_id = $2 AND c.deleted_at IS NULL;
