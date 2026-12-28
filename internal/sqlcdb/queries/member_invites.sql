-- name: ClaimMemberInvite :one
-- Records the first invite of one member; no row when one was already
-- recorded. The row stays locked until the caller's transaction ends, so a
-- concurrent claim of the same member waits for it.
INSERT INTO app_member_invites (instance, email, first_sent_at, last_sent_at)
VALUES ($1, $2, $3, $3)
ON CONFLICT (instance, email) DO NOTHING
RETURNING first_sent_at, last_sent_at, send_count;

-- name: ClaimMemberResend :one
-- Records one more invite of a member (the first when none was recorded).
-- The row stays locked until the caller's transaction ends.
INSERT INTO app_member_invites (instance, email, first_sent_at, last_sent_at)
VALUES ($1, $2, $3, $3)
ON CONFLICT (instance, email) DO UPDATE
SET last_sent_at = excluded.last_sent_at, send_count = app_member_invites.send_count + 1
RETURNING first_sent_at, last_sent_at, send_count;

-- name: GetMemberInvite :one
SELECT first_sent_at, last_sent_at, send_count FROM app_member_invites
WHERE instance = $1 AND email = $2;

-- name: ListMemberInvites :many
SELECT email, first_sent_at, last_sent_at, send_count FROM app_member_invites
WHERE instance = $1
ORDER BY email;
