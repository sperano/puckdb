-- One row per invitation email sent to a members file entry with
-- send_invite: true (`puckdb user send-invites`, internal/memberinvite): the
-- instance the member is invited to and their login email, lower-cased as
-- the members file compares it. A row means the email was submitted to the
-- SMTP server; the next run skips that member. Keyed by email, not
-- app_users: an invitee has usually never logged in.
CREATE TABLE app_member_invites (
    instance text NOT NULL CHECK (instance <> ''),
    email text NOT NULL CHECK (email <> '' AND email = lower(email)),
    sent_at timestamptz NOT NULL,
    PRIMARY KEY (instance, email)
);
