-- name: ListAppMembers :many
SELECT email, name, yahoo_email, invite FROM app_members
WHERE instance = $1
ORDER BY email;

-- name: UpsertAppMember :one
-- Adds or updates one member; no row when the stored member already has
-- these values. inserted tells an added member from an updated one.
INSERT INTO app_members (instance, email, name, yahoo_email, invite)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (instance, email) DO UPDATE
SET name = excluded.name, yahoo_email = excluded.yahoo_email, invite = excluded.invite, updated_at = now()
WHERE (app_members.name, app_members.yahoo_email, app_members.invite)
    IS DISTINCT FROM (excluded.name, excluded.yahoo_email, excluded.invite)
RETURNING (xmax = 0)::boolean AS inserted;
