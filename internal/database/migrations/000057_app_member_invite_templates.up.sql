-- An instance's invitation text (internal/memberinvite): the subject and
-- body `puckdb user send-invites` and sendMauriceInvites render for each
-- member, with {{name}}, {{greeting_fr}}, {{greeting_en}}, {{email}} and
-- {{url}} placeholders. No row: the default text kept in code
-- (memberinvite.DefaultTemplate). Validated before it is written
-- (memberinvite.Template.Validate); the checks below only bound the sizes.
CREATE TABLE app_member_invite_templates (
    instance   text PRIMARY KEY,
    subject    text NOT NULL CHECK (subject <> '' AND char_length(subject) <= 200),
    body       text NOT NULL CHECK (body <> '' AND char_length(body) <= 10000),
    updated_at timestamptz NOT NULL
);
