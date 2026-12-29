-- name: ListAppMembers :many
SELECT email, name, yahoo_email, invite, active FROM app_members
WHERE instance = $1
ORDER BY email;

-- name: UpsertAppMember :one
-- Adds or updates one member; no row when the stored member already has
-- these values. inserted tells an added member from an updated one. A NULL
-- active leaves a stored member's as it is and makes a new one inactive.
INSERT INTO app_members (instance, email, name, yahoo_email, invite, active)
VALUES (@instance, @email, @name, @yahoo_email, @invite, coalesce(sqlc.narg(active)::boolean, false))
ON CONFLICT (instance, email) DO UPDATE
SET name = excluded.name, yahoo_email = excluded.yahoo_email, invite = excluded.invite,
    active = coalesce(sqlc.narg(active)::boolean, app_members.active), updated_at = now()
WHERE (app_members.name, app_members.yahoo_email, app_members.invite, app_members.active)
    IS DISTINCT FROM (excluded.name, excluded.yahoo_email, excluded.invite,
        coalesce(sqlc.narg(active)::boolean, app_members.active))
RETURNING (xmax = 0)::boolean AS inserted;
