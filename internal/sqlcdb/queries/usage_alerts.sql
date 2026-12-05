-- Player change radar alerts (internal/usagealert). The inputs come from
-- usage_features.sql; these store and read the precomputed snapshots.

-- name: LockUsageAlertSeason :exec
-- Serializes the stores of one season until the transaction ends, so a
-- prune sees every committed snapshot and last_seen_at follows store order.
SELECT pg_advisory_xact_lock(hashtextextended('usage-alerts:' || sqlc.arg(season)::integer, 0));

-- name: UpsertUsageAlertSnapshot :one
-- inserted is false when the same identity was stored before: its rows are
-- already there and only last_seen_at moves (clock_timestamp(), as in
-- UpsertPlayerFeatureSnapshot), keeping the greatest input revision any
-- build of it read.
INSERT INTO usage_alert_snapshots (
    season, cutoff, calculation_version, feature_version, detection_version, content_hash,
    final_games, shift_chart_games, play_by_play_games, logs_imported_games, logs_missing_games,
    logs_unverifiable_games, latest_game_date, skaters, goalies, alerts, status_counts,
    input_revision, created_at, last_seen_at
) VALUES (
    sqlc.arg(season), sqlc.arg(cutoff), sqlc.arg(calculation_version), sqlc.arg(feature_version),
    sqlc.arg(detection_version), sqlc.arg(content_hash), sqlc.arg(final_games),
    sqlc.arg(shift_chart_games), sqlc.arg(play_by_play_games), sqlc.arg(logs_imported_games),
    sqlc.arg(logs_missing_games), sqlc.arg(logs_unverifiable_games), sqlc.narg(latest_game_date),
    sqlc.arg(skaters), sqlc.arg(goalies), sqlc.arg(alerts), sqlc.arg(status_counts),
    sqlc.arg(input_revision), clock_timestamp(), clock_timestamp()
)
ON CONFLICT (season, cutoff, calculation_version, content_hash)
DO UPDATE SET last_seen_at = clock_timestamp(),
    input_revision = GREATEST(usage_alert_snapshots.input_revision, EXCLUDED.input_revision)
RETURNING id, created_at, last_seen_at, input_revision, (xmax = 0)::boolean AS inserted;

-- name: CopyUsageAlertPlayers :copyfrom
INSERT INTO usage_alert_players (snapshot_id, player_id, role, team_id, metric_statuses)
VALUES ($1, $2, $3, $4, $5);

-- name: CopyUsageAlerts :copyfrom
INSERT INTO usage_alerts (
    snapshot_id, player_id, role, metric, rank, team_id, category, direction, baseline, recent,
    delta, std_err, z, ci_low, ci_high, supporting_games, games_with_value, regime_break,
    evidence, expires_on
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20
);

-- name: PruneUsageAlertSnapshots :execrows
-- Keeps the season's first sqlc.arg(keep) snapshots in the order of
-- GetLatestUsageAlertSnapshot and the snapshot the store just saved or
-- reused (sqlc.arg(current_id)); players and alerts go with the others
-- (ON DELETE CASCADE).
DELETE FROM usage_alert_snapshots p
WHERE p.season = sqlc.arg(season)
  AND p.id <> sqlc.arg(current_id)
  AND p.id NOT IN (
      SELECT k.id FROM usage_alert_snapshots k
      WHERE k.season = sqlc.arg(season)
      ORDER BY k.cutoff DESC, k.input_revision DESC, k.last_seen_at DESC, k.id
      LIMIT sqlc.arg(keep)::integer
  );

-- name: GetLatestUsageAlertSnapshot :one
-- The season's snapshot with the latest cutoff; among those, the one whose
-- build read the greatest input revision (so a build of older data stored
-- after a newer one is not served), then the one built or rebuilt last.
SELECT id, season, cutoff, calculation_version, feature_version, detection_version, content_hash,
       final_games, shift_chart_games, play_by_play_games, logs_imported_games, logs_missing_games,
       logs_unverifiable_games, latest_game_date, skaters, goalies, alerts, status_counts,
       input_revision, created_at, last_seen_at
FROM usage_alert_snapshots
WHERE season = sqlc.arg(season)
ORDER BY cutoff DESC, input_revision DESC, last_seen_at DESC, id
LIMIT 1;

-- name: HasUsageAlertSnapshot :one
SELECT EXISTS (SELECT 1 FROM usage_alert_snapshots WHERE season = sqlc.arg(season));

-- name: ListUsageAlertPlayers :many
-- The snapshot's players among sqlc.narg(player_ids), or of
-- sqlc.narg(team_id); both NULL: every player.
SELECT player_id, role, team_id, metric_statuses
FROM usage_alert_players
WHERE snapshot_id = sqlc.arg(snapshot_id)
  AND (sqlc.narg(player_ids)::bigint[] IS NULL OR player_id = ANY(sqlc.narg(player_ids)::bigint[]))
  AND (sqlc.narg(team_id)::bigint IS NULL OR team_id = sqlc.narg(team_id)::bigint)
ORDER BY player_id, role;

-- name: ListUsageAlerts :many
-- The snapshot's alerts of sqlc.narg(player_ids) or sqlc.narg(team_id)
-- (both NULL: every alert), in rank order.
SELECT player_id, role, metric, rank, team_id, category, direction, baseline, recent, delta,
       std_err, z, ci_low, ci_high, supporting_games, games_with_value, regime_break, evidence,
       expires_on
FROM usage_alerts
WHERE snapshot_id = sqlc.arg(snapshot_id)
  AND (sqlc.narg(player_ids)::bigint[] IS NULL OR player_id = ANY(sqlc.narg(player_ids)::bigint[]))
  AND (sqlc.narg(team_id)::bigint IS NULL OR team_id = sqlc.narg(team_id)::bigint)
ORDER BY rank;
