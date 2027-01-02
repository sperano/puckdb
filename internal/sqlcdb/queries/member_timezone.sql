-- name: GetUserMemberTimezone :one
-- The time zone of the member row of a user's login email on the user's
-- instance; no row when the user has no member row (or no email), a NULL
-- timezone when the member has none stored.
SELECT m.timezone
FROM app_users u
JOIN app_members m ON m.instance = u.instance AND m.email = lower(u.email)
WHERE u.id = $1;

-- name: SetUserMemberTimezone :one
-- Sets the time zone (NULL clears it) of the member row of a user's login
-- email on the user's instance, and only that row; no row when the user has
-- none. updated_at moves only when the value changes.
UPDATE app_members m
SET timezone = sqlc.narg(timezone)::text,
    updated_at = CASE WHEN m.timezone IS DISTINCT FROM sqlc.narg(timezone)::text THEN now() ELSE m.updated_at END
FROM app_users u
WHERE u.id = sqlc.arg(user_id) AND m.instance = u.instance AND m.email = lower(u.email)
RETURNING m.email;
