-- Strategy lab batch report (internal/simreport, wiki
-- puckdb/simulation-experiments.md): what every pool a batch started
-- produced, read in one repeatable-read snapshot. Each query covers every
-- attempt's pool; the report picks which ones count as results.

-- ListSimReportAgents lists the agents of every pool of a batch.
-- name: ListSimReportAgents :many
SELECT a.pool_id, a.id AS agent_id, a.draft_position, a.provider, a.model
FROM sim_agents a
JOIN sim_experiment_attempts t ON t.pool_id = a.pool_id
JOIN sim_experiment_runs r ON r.id = t.run_id
WHERE r.batch_id = $1
ORDER BY a.pool_id, a.draft_position, a.id;

-- ListSimReportFinalStandings gives each agent's roto points on its
-- pool's last standings day, with the pool's first and last standings day.
-- name: ListSimReportFinalStandings :many
WITH pools AS (
    SELECT t.pool_id
    FROM sim_experiment_attempts t
    JOIN sim_experiment_runs r ON r.id = t.run_id
    WHERE r.batch_id = $1
), days AS (
    SELECT s.pool_id, MIN(s.date)::date AS first_day, MAX(s.date)::date AS last_day
    FROM sim_standings s
    JOIN pools p ON p.pool_id = s.pool_id
    GROUP BY s.pool_id
)
SELECT s.pool_id, s.agent_id, d.first_day, d.last_day,
       SUM(s.roto_points)::float8 AS roto_points
FROM sim_standings s
JOIN days d ON d.pool_id = s.pool_id AND s.date = d.last_day
GROUP BY s.pool_id, s.agent_id, d.first_day, d.last_day
ORDER BY s.pool_id, s.agent_id;

-- ListSimReportTurnUsage sums every agent's turns by provider, model,
-- status and whether the turn recorded a zero cost (which the report
-- reads as unknown for a provider that would have billed it).
-- name: ListSimReportTurnUsage :many
SELECT u.pool_id, u.agent_id, u.provider, u.model, u.status,
       (u.cost_usd = 0)::bool AS zero_cost,
       COUNT(*)::int AS turns,
       COALESCE(SUM(u.rounds), 0)::bigint AS rounds,
       COALESCE(SUM(u.prompt_tokens), 0)::bigint AS prompt_tokens,
       COALESCE(SUM(u.completion_tokens), 0)::bigint AS completion_tokens,
       COALESCE(SUM(u.cache_creation_tokens), 0)::bigint AS cache_creation_tokens,
       COALESCE(SUM(u.cache_read_tokens), 0)::bigint AS cache_read_tokens,
       COALESCE(SUM(u.cost_usd), 0)::float8 AS cost_usd,
       COALESCE(SUM(u.latency_ms), 0)::bigint AS latency_ms,
       MIN(u.sim_date)::date AS first_day
FROM sim_agent_turns u
JOIN sim_experiment_attempts t ON t.pool_id = u.pool_id
JOIN sim_experiment_runs r ON r.id = t.run_id
WHERE r.batch_id = $1
GROUP BY u.pool_id, u.agent_id, u.provider, u.model, u.status, (u.cost_usd = 0)
ORDER BY u.pool_id, u.agent_id, u.provider, u.model, u.status, zero_cost;

-- ListSimReportToolUsage counts every agent's tool calls by tool and
-- outcome.
-- name: ListSimReportToolUsage :many
SELECT u.pool_id, u.agent_id, c.tool_name, c.outcome, COUNT(*)::int AS calls
FROM sim_agent_tool_calls c
JOIN sim_agent_turns u ON u.id = c.turn_id
JOIN sim_experiment_attempts t ON t.pool_id = u.pool_id
JOIN sim_experiment_runs r ON r.id = t.run_id
WHERE r.batch_id = $1
GROUP BY u.pool_id, u.agent_id, c.tool_name, c.outcome
ORDER BY u.pool_id, u.agent_id, c.tool_name, c.outcome;
