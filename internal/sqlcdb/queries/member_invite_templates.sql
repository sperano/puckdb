-- name: GetMemberInviteTemplate :one
SELECT subject, body, updated_at FROM app_member_invite_templates
WHERE instance = $1;

-- name: UpsertMemberInviteTemplate :one
INSERT INTO app_member_invite_templates (instance, subject, body, updated_at)
VALUES ($1, $2, $3, $4)
ON CONFLICT (instance) DO UPDATE
SET subject = excluded.subject, body = excluded.body, updated_at = excluded.updated_at
RETURNING updated_at;

-- name: DeleteMemberInviteTemplate :execrows
DELETE FROM app_member_invite_templates WHERE instance = $1;
