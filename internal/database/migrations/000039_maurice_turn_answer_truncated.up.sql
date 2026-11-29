-- A turn whose final response had no text and stopped at its token budget,
-- even after the retries with a larger one, fails as 'answer_truncated'
-- instead of 'empty_answer'.
ALTER TABLE maurice_turns DROP CONSTRAINT maurice_turns_error_class_check;
ALTER TABLE maurice_turns ADD CONSTRAINT maurice_turns_error_class_check
    CHECK (error_class IN
        ('timeout', 'cancelled', 'provider_error', 'tool_error', 'internal_error', 'abandoned', 'empty_answer',
         'answer_truncated'));
