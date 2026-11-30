DROP INDEX ux_sim_transactions_autopilot_lineup_done;
DELETE FROM sim_transactions WHERE type = 'autopilot_lineup_done';

ALTER TABLE sim_pools
    DROP CONSTRAINT ck_sim_pools_lineup_mode,
    DROP COLUMN lineup_mode;
