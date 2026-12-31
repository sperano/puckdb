-- Back to one template per instance: the French template is kept, the
-- English one is dropped.
DELETE FROM app_member_invite_templates WHERE language <> 'fr';
ALTER TABLE app_member_invite_templates DROP CONSTRAINT app_member_invite_templates_pkey;
ALTER TABLE app_member_invite_templates DROP COLUMN language;
ALTER TABLE app_member_invite_templates ADD PRIMARY KEY (instance);
