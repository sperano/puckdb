-- name: ClaimMemberInvite :one
-- Records the invite of one member; no row when it was already recorded.
-- The row stays locked until the caller's transaction ends, so a concurrent
-- claim of the same member waits for it.
INSERT INTO app_member_invites (instance, email, sent_at)
VALUES ($1, $2, $3)
ON CONFLICT (instance, email) DO NOTHING
RETURNING sent_at;

-- name: GetMemberInviteSentAt :one
SELECT sent_at FROM app_member_invites
WHERE instance = $1 AND email = $2;

-- name: ListMemberInvites :many
SELECT email, sent_at FROM app_member_invites
WHERE instance = $1
ORDER BY email;
