-- The emails Cloudflare Access was last applied with, per API instance
-- (internal/memberadmin): hollingsworth's recipe (`just cloudflared`) feeds
-- the Access policy's email list from the instance's members
-- (`puckdb user access-list`) and, after a successful apply, records the
-- set it applied (`puckdb user record-access`). Comparing it with
-- app_members tells the admin which members Access does not admit yet and
-- which removed members it still admits. Emails are stored lower-cased, as
-- members are compared. Not keyed to app_members: a deleted member's grant
-- stays until the next apply revokes it.
CREATE TABLE app_member_access_grants (
    instance text NOT NULL CHECK (instance <> ''),
    email text NOT NULL CHECK (email <> '' AND email = lower(email)),
    applied_at timestamptz NOT NULL,
    PRIMARY KEY (instance, email)
);

-- The last recorded apply per instance, so an apply of an empty set still
-- has a time. A recorded apply replaces the instance's grants and this row
-- in one transaction.
CREATE TABLE app_member_access_applies (
    instance text PRIMARY KEY CHECK (instance <> ''),
    applied_at timestamptz NOT NULL,
    emails integer NOT NULL CHECK (emails >= 0)
);
