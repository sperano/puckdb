-- The {{greeting_fr}} and {{greeting_en}} invitation placeholders are gone
-- (internal/memberinvite): a template writes its greeting around {{name}}.
-- A stored template using them is rewritten with the text they gave a named
-- member, so the read that validates it (and would refuse an unknown
-- placeholder) keeps working; updated_at stays, the text is the admin's.
-- A row the rewrite would push past the length checks (two more characters
-- per use) is left as it is: its read then fails, naming the placeholder,
-- until an admin edits or resets it.
UPDATE app_member_invite_templates
SET subject = replace(replace(subject, '{{greeting_fr}}', 'Bonjour {{name}},'), '{{greeting_en}}', 'Hi {{name}},'),
    body    = replace(replace(body, '{{greeting_fr}}', 'Bonjour {{name}},'), '{{greeting_en}}', 'Hi {{name}},')
WHERE (strpos(subject || body, '{{greeting_fr}}') > 0 OR strpos(subject || body, '{{greeting_en}}') > 0)
  AND char_length(replace(replace(subject, '{{greeting_fr}}', 'Bonjour {{name}},'), '{{greeting_en}}', 'Hi {{name}},')) <= 200
  AND char_length(replace(replace(body, '{{greeting_fr}}', 'Bonjour {{name}},'), '{{greeting_en}}', 'Hi {{name}},')) <= 10000;
