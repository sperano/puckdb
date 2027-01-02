-- name: ListAdminMembers :many
-- Every member of one instance with its invitation record and the login
-- tracking of the instance's users with its login email: first login and
-- latest session activity over every such user (an email may belong to
-- several login subjects).
SELECT m.email, m.name, m.yahoo_email, m.invite, m.active, m.timezone, m.created_at, m.updated_at,
    i.first_sent_at, i.last_sent_at, i.send_count,
    l.users::integer AS login_users,
    l.first_login_at::timestamptz AS first_login_at,
    l.last_activity_at::timestamptz AS last_activity_at
FROM app_members m
LEFT JOIN app_member_invites i ON i.instance = m.instance AND i.email = m.email
CROSS JOIN LATERAL (
    SELECT count(DISTINCT u.id) AS users, min(u.first_seen_at) AS first_login_at,
        max(s.last_activity_at) AS last_activity_at
    FROM app_users u
    LEFT JOIN app_sessions s ON s.user_id = u.id
    WHERE u.instance = m.instance AND lower(u.email) = m.email
) l
WHERE m.instance = $1
ORDER BY m.email;

-- name: ListUnlistedAppUsers :many
-- The users of one instance whose login email (none included) has no
-- member row, with their latest session activity.
SELECT u.id, u.auth_provider, u.username, u.display_name, u.email, u.first_seen_at,
    (SELECT max(s.last_activity_at) FROM app_sessions s WHERE s.user_id = u.id)::timestamptz AS last_activity_at
FROM app_users u
WHERE u.instance = $1
    AND (u.email IS NULL OR NOT EXISTS (
        SELECT 1 FROM app_members m WHERE m.instance = u.instance AND m.email = lower(u.email)))
ORDER BY u.first_seen_at, u.id;

-- name: GetAppMemberForUpdate :one
SELECT email, name, yahoo_email, invite, active, timezone FROM app_members
WHERE instance = $1 AND email = $2
FOR UPDATE;

-- name: InsertAppMember :one
-- Adds one member; no row when the instance already has the email.
INSERT INTO app_members (instance, email, name, yahoo_email, invite, active)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (instance, email) DO NOTHING
RETURNING email;

-- name: UpdateAppMember :exec
UPDATE app_members
SET name = $3, yahoo_email = $4, invite = $5, active = $6, timezone = $7, updated_at = now()
WHERE instance = $1 AND email = $2;

-- name: SetAppMemberActive :exec
UPDATE app_members SET active = $3, updated_at = now()
WHERE instance = $1 AND email = $2;

-- name: DeleteAppMember :one
-- Deletes one member row (its users, sessions and invites stay); no row
-- when there is none.
DELETE FROM app_members WHERE instance = $1 AND email = $2
RETURNING email;
