-- Maurice answer surveys (internal/maurice/survey.go): Maurice now and then
-- asks the user to rate an answer (bad, fine, good) or dismiss the question.
-- PuckDB decides when, so every client asks on the same schedule: when a
-- succeeded turn is committed, it is offered a survey (survey_offered_at set
-- in the same transaction) when its conversation has no survey yet, it is at
-- least its conversation's maurice.SurveyMinTurns-th succeeded turn, and the
-- user was offered none for maurice.SurveyCooldown. A failed or cancelled
-- turn is never offered one. Additive: a pod from before this migration
-- never reads or writes the column and offers nothing.
ALTER TABLE maurice_turns ADD COLUMN survey_offered_at timestamp with time zone,
    ADD CONSTRAINT maurice_turns_survey_succeeded
        CHECK (survey_offered_at IS NULL OR status = 'succeeded');

-- The cooldown reads a user's latest offer; the conversation rule reads a
-- conversation's offer.
CREATE INDEX maurice_turns_user_survey_offered
    ON maurice_turns (user_id, survey_offered_at) WHERE survey_offered_at IS NOT NULL;
CREATE UNIQUE INDEX maurice_turns_one_survey_per_conversation
    ON maurice_turns (conversation_id) WHERE survey_offered_at IS NOT NULL;

-- One answer per offered turn (the primary key), by the turn's owner. A
-- dismissal is an answer. Stored times are UTC (timestamptz).
CREATE TABLE maurice_survey_responses (
    turn_id uuid PRIMARY KEY,
    conversation_id uuid NOT NULL,
    user_id uuid NOT NULL REFERENCES app_users(id),
    rating text NOT NULL CHECK (rating IN ('bad', 'fine', 'good', 'dismissed')),
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    FOREIGN KEY (turn_id, conversation_id)
        REFERENCES maurice_turns(id, conversation_id) ON DELETE CASCADE
);
