-- An API instance's members (internal/appuser): who a login email is (first
-- name), the Yahoo email whose teams are theirs, and whether
-- `puckdb user send-invites` invites them. Replaces the members file
-- (--maurice-members) as the source of truth, so members can be edited
-- without a restart. The login email is stored lower-cased, as it is
-- compared: the key is (instance, lower(email)). Deleting a member deletes
-- the row only: its app_users row, sessions, conversations and invites stay.
CREATE TABLE app_members (
    instance text NOT NULL CHECK (instance <> ''),
    email text NOT NULL CHECK (email <> '' AND email = lower(email)),
    -- NULL: no name, the login provider's is used.
    name text CHECK (name <> ''),
    -- NULL: only the login email is matched against Yahoo managers.
    yahoo_email text CHECK (yahoo_email <> ''),
    invite boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (instance, email)
);

-- An invitation can be sent again on explicit request
-- (`user send-invites --invite-resend`): the row keeps the first and the last
-- send and how many were sent.
ALTER TABLE app_member_invites RENAME COLUMN sent_at TO first_sent_at;
ALTER TABLE app_member_invites
    ADD COLUMN last_sent_at timestamptz,
    ADD COLUMN send_count integer NOT NULL DEFAULT 1 CHECK (send_count >= 1);
UPDATE app_member_invites SET last_sent_at = first_sent_at;
ALTER TABLE app_member_invites
    ALTER COLUMN last_sent_at SET NOT NULL,
    ADD CONSTRAINT app_member_invites_sent_order CHECK (last_sent_at >= first_sent_at);
