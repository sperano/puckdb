-- A member's time zone (internal/membertz): the IANA name (validated with
-- Go's time.LoadLocation before it is written) whose date and time Maurice
-- gives as "today" in the member's turns; NULL = the instance's default
-- (--maurice-time-zone). Stored timestamps stay UTC.
-- Additive and nullable with no default: a pod from before this migration
-- never reads or writes the column, and its member writes leave it as is.
ALTER TABLE app_members ADD COLUMN timezone text
    CONSTRAINT app_members_timezone_length CHECK (char_length(timezone) BETWEEN 1 AND 64);
