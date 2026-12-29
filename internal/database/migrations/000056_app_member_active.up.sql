-- Whether a member is active (internal/memberadmin): only active members are
-- in the email list Cloudflare Access is applied with
-- (`puckdb user access-list`), and an inactive member is never invited.
-- Every existing member starts inactive, and so does a new one unless made
-- active, so adding a member never widens Access by accident.
ALTER TABLE app_members ADD COLUMN active boolean NOT NULL DEFAULT false;
