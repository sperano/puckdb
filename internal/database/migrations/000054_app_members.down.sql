ALTER TABLE app_member_invites
    DROP CONSTRAINT app_member_invites_sent_order,
    DROP COLUMN send_count,
    DROP COLUMN last_sent_at;
ALTER TABLE app_member_invites RENAME COLUMN first_sent_at TO sent_at;
DROP TABLE app_members;
