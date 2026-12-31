-- One invitation template per instance and language (internal/memberinvite):
-- French ('fr') and English ('en'), each with its own built-in default kept
-- in code (memberinvite.DefaultTemplate); a bilingual invitation is composed
-- from the two by memberinvite.Compose, never stored.
--
-- Migration rule: a row stored before this migration (one text, usually
-- holding both languages) becomes its instance's French template, unchanged;
-- the instance's English template is the built-in one until set.
ALTER TABLE app_member_invite_templates
    ADD COLUMN language text NOT NULL DEFAULT 'fr' CHECK (language IN ('fr', 'en'));
ALTER TABLE app_member_invite_templates ALTER COLUMN language DROP DEFAULT;
ALTER TABLE app_member_invite_templates DROP CONSTRAINT app_member_invite_templates_pkey;
ALTER TABLE app_member_invite_templates ADD PRIMARY KEY (instance, language);
