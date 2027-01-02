DROP TABLE maurice_survey_responses;
DROP INDEX maurice_turns_one_survey_per_conversation;
DROP INDEX maurice_turns_user_survey_offered;
ALTER TABLE maurice_turns DROP CONSTRAINT maurice_turns_survey_succeeded,
    DROP COLUMN survey_offered_at;
