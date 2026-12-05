-- Player feature snapshots (internal/playerfeature). The input queries read
-- every regular-season game of a season dated on or before the cutoff, and
-- their box-score rows; playerfeature decides which games are final.

-- name: ListPlayerFeatureGames :many
SELECT id, game_date, game_state, game_schedule_state, home_team_id, away_team_id
FROM games
WHERE season = sqlc.arg(season) AND game_type = 'regular_season'
  AND game_date <= sqlc.arg(cutoff)::date
ORDER BY game_date, id;

-- name: ListPlayerFeatureSkaterRows :many
SELECT s.game_id, s.player_id, s.team_id, s.toi_seconds, s.goals, s.assists, s.points,
       s.plus_minus, s.shots_on_goal, s.power_play_goals, s.power_play_points, s.hits,
       s.blocked_shots, s.penalty_minutes
FROM game_skater_stats s
JOIN games g ON g.id = s.game_id
WHERE g.season = sqlc.arg(season) AND g.game_type = 'regular_season'
  AND g.game_date <= sqlc.arg(cutoff)::date
ORDER BY g.game_date, s.game_id, s.player_id;

-- name: ListPlayerFeatureGoalieRows :many
SELECT s.game_id, s.player_id, s.team_id, s.starter, s.decision, s.toi_seconds,
       s.shots_against, s.saves, s.goals_against
FROM game_goalie_stats s
JOIN games g ON g.id = s.game_id
WHERE g.season = sqlc.arg(season) AND g.game_type = 'regular_season'
  AND g.game_date <= sqlc.arg(cutoff)::date
ORDER BY g.game_date, s.game_id, s.player_id;

-- name: LockPlayerFeatureSeason :exec
-- Serializes the stores of one season until the transaction ends, so a
-- prune sees every committed snapshot and last_seen_at follows store order.
SELECT pg_advisory_xact_lock(hashtextextended('player-features:' || sqlc.arg(season)::integer, 0));

-- name: UpsertPlayerFeatureSnapshot :one
-- inserted is false when the same identity was stored before: its rows are
-- already there and only last_seen_at moves. clock_timestamp(), not now():
-- the store runs under LockPlayerFeatureSeason, and the transaction's start
-- can precede a store that committed while it waited. A reused snapshot
-- keeps the greatest input revision any build of it read: the rows were the
-- same at that revision, so it is fresh up to there.
INSERT INTO player_feature_snapshots (
    season, cutoff, calculation_version, input_hash, final_games, complete_games,
    partial_games, missing_games, unfinished_games, latest_game_date, skaters, goalies,
    created_at, last_seen_at, input_revision
) VALUES (
    sqlc.arg(season), sqlc.arg(cutoff), sqlc.arg(calculation_version), sqlc.arg(input_hash),
    sqlc.arg(final_games), sqlc.arg(complete_games), sqlc.arg(partial_games),
    sqlc.arg(missing_games), sqlc.arg(unfinished_games), sqlc.narg(latest_game_date),
    sqlc.arg(skaters), sqlc.arg(goalies), clock_timestamp(), clock_timestamp(),
    sqlc.arg(input_revision)
)
ON CONFLICT (season, cutoff, calculation_version, input_hash)
DO UPDATE SET last_seen_at = clock_timestamp(),
    input_revision = GREATEST(player_feature_snapshots.input_revision, EXCLUDED.input_revision)
RETURNING id, created_at, last_seen_at, input_revision, (xmax = 0)::boolean AS inserted;

-- name: CopyPlayerFeatureSkaterWindows :copyfrom
INSERT INTO player_feature_skater_windows (
    snapshot_id, player_id, game_window, team_id, games_played, first_game_date,
    last_game_date, toi_seconds, goals, assists, points, plus_minus, shots_on_goal,
    power_play_goals, power_play_points, hits, blocked_shots, penalty_minutes
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18
);

-- name: CopyPlayerFeatureGoalieWindows :copyfrom
INSERT INTO player_feature_goalie_windows (
    snapshot_id, player_id, game_window, team_id, games_played, first_game_date,
    last_game_date, games_started, toi_seconds, shots_against, saves, goals_against,
    wins, losses, ot_losses, shutouts
) VALUES (
    $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16
);

-- name: PrunePlayerFeatureSnapshots :execrows
-- Keeps the season's first sqlc.arg(keep) snapshots in the order of
-- GetLatestPlayerFeatureSnapshot (latest cutoff, then last seen), and the
-- snapshot the store just saved or reused (sqlc.arg(current_id)) even when
-- its cutoff is older; the window rows go with the others (ON DELETE
-- CASCADE).
DELETE FROM player_feature_snapshots p
WHERE p.season = sqlc.arg(season)
  AND p.id <> sqlc.arg(current_id)
  AND p.id NOT IN (
      SELECT k.id FROM player_feature_snapshots k
      WHERE k.season = sqlc.arg(season)
      ORDER BY k.cutoff DESC, k.last_seen_at DESC, k.id
      LIMIT sqlc.arg(keep)::integer
  );

-- name: GetLatestPlayerFeatureSnapshot :one
-- The season's snapshot with the latest cutoff; among those, the one built
-- or rebuilt last (a reverted correction makes its older snapshot current).
SELECT id, season, cutoff, calculation_version, input_hash, final_games, complete_games,
       partial_games, missing_games, unfinished_games, latest_game_date, skaters, goalies,
       created_at, last_seen_at, input_revision
FROM player_feature_snapshots
WHERE season = sqlc.arg(season)
ORDER BY cutoff DESC, last_seen_at DESC, id
LIMIT 1;

-- name: ListPlayerFeatureSkaterWindows :many
-- Every skater of the snapshot, or only sqlc.narg(player_ids) when given.
SELECT player_id, game_window, team_id, games_played, first_game_date, last_game_date,
       toi_seconds, goals, assists, points, plus_minus, shots_on_goal, power_play_goals,
       power_play_points, hits, blocked_shots, penalty_minutes
FROM player_feature_skater_windows
WHERE snapshot_id = sqlc.arg(snapshot_id)
  AND (sqlc.narg(player_ids)::bigint[] IS NULL OR player_id = ANY(sqlc.narg(player_ids)::bigint[]))
ORDER BY player_id, game_window;

-- name: ListPlayerFeatureGoalieWindows :many
-- Every goalie of the snapshot, or only sqlc.narg(player_ids) when given.
SELECT player_id, game_window, team_id, games_played, first_game_date, last_game_date,
       games_started, toi_seconds, shots_against, saves, goals_against, wins, losses,
       ot_losses, shutouts
FROM player_feature_goalie_windows
WHERE snapshot_id = sqlc.arg(snapshot_id)
  AND (sqlc.narg(player_ids)::bigint[] IS NULL OR player_id = ANY(sqlc.narg(player_ids)::bigint[]))
ORDER BY player_id, game_window;

-- name: BumpPlayerFeatureInputRevision :exec
-- Records that an import may have changed the season's feature inputs; run
-- after the import's writes are committed (see migration 000044).
INSERT INTO player_feature_input_revisions (season, revision, changed_at)
VALUES (sqlc.arg(season), 1, clock_timestamp())
ON CONFLICT (season) DO UPDATE
SET revision = player_feature_input_revisions.revision + 1, changed_at = clock_timestamp();

-- name: GetPlayerFeatureInputRevision :one
-- The season's input revision and when it last moved; no row: never bumped.
SELECT revision, changed_at FROM player_feature_input_revisions WHERE season = sqlc.arg(season);

-- name: GetPlayerFeatureSeasonLastGameDate :one
-- The date of the season's last regular-season game, scheduled or played;
-- NULL when the season has none.
SELECT max(game_date)::date AS last_game_date
FROM games
WHERE season = sqlc.arg(season) AND game_type = 'regular_season';

-- name: HasPlayerFeatureSnapshot :one
SELECT EXISTS (SELECT 1 FROM player_feature_snapshots WHERE season = sqlc.arg(season));
