-- One invitation template per instance and language (internal/memberinvite):
-- French ('fr') and English ('en'), each with its own built-in default kept
-- in code (memberinvite.DefaultTemplate); a bilingual invitation is composed
-- from the two by memberinvite.Compose, never stored.
--
-- Migration rule: a row stored before this migration (one text, usually
-- holding both languages) becomes its instance's French template, unchanged;
-- the instance's English template is the built-in one until set. Such a row
-- that already holds both languages makes a BOTH send (the default) repeat
-- the English part, followed by the built-in English text: that instance's
-- admin must set its French template to the French part alone (or reset it),
-- and set the English one if it differs from the built-in text.
--
-- Rollout: an api pod of the previous build upserts with ON CONFLICT
-- (instance) and no language, which this schema refuses, so its template
-- saves fail until it is replaced; once an English row exists, its reads
-- (sends, previews) may get that row, and its reset deletes both languages.
-- Accepted:
-- the window is one api rollout of an admin-only field that is off by
-- default, and a two-release split of the key change costs more than it.
ALTER TABLE app_member_invite_templates
    ADD COLUMN language text NOT NULL DEFAULT 'fr' CHECK (language IN ('fr', 'en'));
ALTER TABLE app_member_invite_templates ALTER COLUMN language DROP DEFAULT;
ALTER TABLE app_member_invite_templates DROP CONSTRAINT app_member_invite_templates_pkey;
ALTER TABLE app_member_invite_templates ADD PRIMARY KEY (instance, language);
