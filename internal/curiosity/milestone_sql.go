package curiosity

import (
	"fmt"
	"strings"
)

// The milestone queries share one shape: the stat's season totals
// (src_rows), a candidate set (cand), the candidates' box-score rows in
// career order with the running total and games played (r), and the
// verdict per player (every season's box-score sum equals its total, none
// NULL). $1 is the game type. reachedSQL and playerMilestonesSQL take the
// candidate set from $2; upcomingSQL takes the margin as $2, its
// candidates being the role's active players.

// sourceRowsSQL is the season totals CTE of a role, summed over a season's
// rows (stints).
func sourceRowsSQL(def milestoneDef) string {
	if def.role == RoleGoalie {
		return fmt.Sprintf(`SELECT t.player_id, t.season, sum(t.%[1]s) AS total, false AS has_null
  FROM club_goalie_stats t WHERE t.game_type = $1::game_type GROUP BY 1, 2`, def.sourceColumn)
	}
	return fmt.Sprintf(`SELECT t.player_id, t.season, sum(t.%[1]s) AS total, bool_or(t.%[1]s IS NULL) AS has_null
  FROM player_season_totals t WHERE t.league_abbrev = 'NHL' AND t.game_type = $1::game_type GROUP BY 1, 2`,
		def.sourceColumn)
}

// boxRowsSQL is the candidates' box-score rows with running totals.
func boxRowsSQL(def milestoneDef) string {
	table, filter := "game_skater_stats s", ""
	if def.role == RoleGoalie {
		table, filter = "game_goalie_stats s", " AND s.toi_seconds > 0"
	}
	return fmt.Sprintf(`SELECT s.player_id, g.id AS game_id, g.game_date, g.season, s.team_id, %[1]s AS opp_id,
         %[2]s AS v, sum(%[2]s) OVER w AS cum, row_number() OVER w AS gp
  FROM %[3]s JOIN games g ON g.id = s.game_id
  WHERE s.player_id IN (SELECT player_id FROM cand) AND `+finalGameSQL+`%[4]s
  WINDOW w AS (PARTITION BY s.player_id ORDER BY g.game_date, g.id)`, oppTeamSQL, def.value, table, filter)
}

// milestoneCTEs joins the shared CTEs around a candidate query.
func milestoneCTEs(def milestoneDef, candidates string) string {
	return `WITH src_rows AS (` + sourceRowsSQL(def) + `),
cand AS (` + candidates + `),
r AS (` + boxRowsSQL(def) + `),
box AS (SELECT player_id, season, sum(v) AS total FROM r GROUP BY 1, 2),
seasons AS (
  SELECT COALESCE(b.player_id, t.player_id) AS player_id, COALESCE(b.season, t.season) AS season,
         COALESCE(t.has_null, false) AS has_null, COALESCE(b.total, 0) AS box_total, COALESCE(t.total, 0) AS src_total,
         (b.total IS NOT NULL AND t.total IS NOT NULL AND NOT t.has_null AND b.total = t.total) AS ok
  FROM box b
  FULL JOIN (SELECT * FROM src_rows WHERE player_id IN (SELECT player_id FROM cand)) t
    ON t.player_id = b.player_id AND t.season = b.season
),
verdict AS (
  SELECT player_id, bool_and(ok) AS ok, bool_or(has_null) AS has_null,
         COALESCE(array_agg(season ORDER BY season) FILTER (WHERE NOT ok), '{}') AS bad,
         sum(box_total) AS box_total, sum(src_total) AS src_total
  FROM seasons GROUP BY player_id
)
`
}

// crossingsSQL lists every milestone value a row reached, at step $step.
func crossingsSQL(def milestoneDef) string {
	return fmt.Sprintf(`SELECT r.*, k * %[1]d AS milestone FROM r
  CROSS JOIN LATERAL generate_series((r.cum - r.v) / %[1]d + 1, r.cum / %[1]d) AS k`, def.step)
}

// milestoneSelect is the shared projection: the player, his verdict and
// his crossing x (NULL columns when none).
const milestoneSelect = `
SELECT v.player_id, COALESCE(p.first_name || ' ' || p.last_name, ''), p.birth_date, v.ok, v.has_null, v.bad,
       x.game_id, x.game_date, x.season, x.team_id, ot.abbrev, x.opp_id, xt.abbrev, x.v, x.cum, x.gp, x.milestone
FROM verdict v
LEFT JOIN players p ON p.id = v.player_id
`

// crossingJoins name the crossing's teams.
const crossingJoins = `
LEFT JOIN season_teams ot ON ot.season = x.season AND ot.team_id = x.team_id
LEFT JOIN season_teams xt ON xt.season = x.season AND xt.team_id = x.opp_id
`

// reachedSQL lists the players who reached value $2: verified ones with
// their milestone game, unverifiable ones whose box-score or season total
// reaches it. Candidates are the players whose season totals reach $2 or
// hold a NULL: a player whose totals stay below while his box scores
// reach it is not seen.
func reachedSQL(def milestoneDef) string {
	cand := `SELECT player_id FROM src_rows GROUP BY player_id HAVING sum(total) >= $2 OR bool_or(has_null)`
	return milestoneCTEs(def, cand) + milestoneSelect +
		`LEFT JOIN (` + crossingsSQL(def) + `) x ON x.player_id = v.player_id AND x.milestone = $2` + crossingJoins +
		`WHERE (v.ok AND x.game_id IS NOT NULL) OR (NOT v.ok AND GREATEST(v.box_total, v.src_total) >= $2)
ORDER BY v.player_id`
}

// playerMilestonesSQL lists every milestone of player $2.
func playerMilestonesSQL(def milestoneDef) string {
	return milestoneCTEs(def, `SELECT $2::bigint AS player_id`) + milestoneSelect +
		`LEFT JOIN (` + crossingsSQL(def) + `) x ON x.player_id = v.player_id` + crossingJoins +
		`ORDER BY x.milestone`
}

// upcomingSQL lists the active players of the role within $2 of their
// next milestone, with their box-score total and games played.
func upcomingSQL(def milestoneDef) string {
	goalie := "p.position = 'G'"
	if def.role == RoleSkater {
		goalie = "p.position IS DISTINCT FROM 'G'"
	}
	cand := `SELECT p.id AS player_id FROM players p WHERE p.is_active AND ` + goalie
	return milestoneCTEs(def, cand) + strings.TrimSpace(fmt.Sprintf(`
SELECT v.player_id, COALESCE(p.first_name || ' ' || p.last_name, ''), v.ok, v.has_null, v.bad, t.total, t.gp, t.last_date
FROM verdict v
JOIN (SELECT player_id, max(cum) AS total, max(gp) AS gp, max(game_date) AS last_date FROM r GROUP BY 1) t
  ON t.player_id = v.player_id
LEFT JOIN players p ON p.id = v.player_id
WHERE (t.total / %[1]d + 1) * %[1]d - t.total <= $2
ORDER BY (t.total / %[1]d + 1) * %[1]d - t.total, v.player_id`, def.step))
}
