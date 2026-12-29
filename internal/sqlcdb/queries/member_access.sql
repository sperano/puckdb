-- name: ListActiveAppMemberEmails :many
-- One instance's active member login emails (stored lower-cased), sorted:
-- the email list Cloudflare Access is fed with.
SELECT email FROM app_members WHERE instance = $1 AND active ORDER BY email;

-- name: ListAppMemberAccessGrants :many
-- The emails Cloudflare Access was last applied with on one instance.
SELECT email FROM app_member_access_grants WHERE instance = $1 ORDER BY email;

-- name: GetAppMemberAccessApply :one
-- One instance's last recorded apply; no row before the first.
SELECT applied_at, emails FROM app_member_access_applies WHERE instance = $1;

-- name: UpsertAppMemberAccessApply :exec
-- Records an apply; locks the instance's row, so concurrent records of one
-- instance replace its grants one after the other.
INSERT INTO app_member_access_applies (instance, applied_at, emails)
VALUES ($1, $2, $3)
ON CONFLICT (instance) DO UPDATE SET applied_at = EXCLUDED.applied_at, emails = EXCLUDED.emails;

-- name: DeleteAppMemberAccessGrants :exec
DELETE FROM app_member_access_grants WHERE instance = $1;

-- name: InsertAppMemberAccessGrants :exec
-- Inserts the lower-cased, distinct emails of one apply.
INSERT INTO app_member_access_grants (instance, email, applied_at)
SELECT @instance::text, unnest(@emails::text[]), @applied_at::timestamptz;
