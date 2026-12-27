-- A turn's prompt (message 0, role user) used to be stored under the time the
-- turn committed, so a prompt sent before midnight UTC and committed after it
-- replayed under the next day's date prefix (internal/maurice/history.go).
-- Prompts are now stored under their send time; give the earlier ones whose
-- commit fell on another UTC date their turn's start, the time they were sent.
UPDATE maurice_messages AS m
SET created_at = t.started_at
FROM maurice_turns AS t
WHERE m.turn_id = t.id
  AND m.message_number = 0
  AND m.role = 'user'
  AND (m.created_at AT TIME ZONE 'UTC')::date <> (t.started_at AT TIME ZONE 'UTC')::date;
