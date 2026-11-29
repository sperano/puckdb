-- The previous class set has no 'answer_truncated'; such turns become
-- 'empty_answer' turns, still failed, as they were classed before.
UPDATE maurice_turns SET error_class = 'empty_answer' WHERE error_class = 'answer_truncated';
ALTER TABLE maurice_turns DROP CONSTRAINT maurice_turns_error_class_check;
ALTER TABLE maurice_turns ADD CONSTRAINT maurice_turns_error_class_check
    CHECK (error_class IN
        ('timeout', 'cancelled', 'provider_error', 'tool_error', 'internal_error', 'abandoned', 'empty_answer'));
