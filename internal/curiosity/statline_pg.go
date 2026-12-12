package curiosity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// sqlArgs numbers the positional arguments of a generated query.
type sqlArgs []any

func (a *sqlArgs) add(v any) string {
	*a = append(*a, v)
	return fmt.Sprintf("$%d", len(*a))
}

// roleTables are the box-score table and row filter of each role.
var roleTables = map[Role]string{
	RoleSkater: "game_skater_stats s",
	RoleGoalie: "game_goalie_stats s",
}

// ownScoreSQL and oppScoreSQL are the row's team's and opponent's scores.
const (
	ownScoreSQL = `CASE WHEN s.team_id = g.home_team_id THEN g.home_team_score ELSE g.away_team_score END`
	oppScoreSQL = `CASE WHEN s.team_id = g.home_team_id THEN g.away_team_score ELSE g.home_team_score END`
	oppTeamSQL  = `CASE WHEN s.team_id = g.home_team_id THEN g.away_team_id ELSE g.home_team_id END`
)

// statLineFrom builds the FROM and WHERE of the rows passing the query's
// filters in the searched seasons (no condition).
// joins are added after the games join.
func statLineFrom(q StatLineQuery, from, to int, joins string, args *sqlArgs) string {
	role := q.role()
	var b strings.Builder
	fmt.Fprintf(&b, "FROM %s JOIN games g ON g.id = s.game_id %s WHERE g.game_type = %s::game_type",
		roleTables[role], joins, args.add(string(q.GameType)))
	fmt.Fprintf(&b, " AND g.game_state IN ('OFF', 'FINAL') AND g.season BETWEEN %s AND %s",
		args.add(from), args.add(to))
	if role == RoleGoalie {
		b.WriteString(" AND s.toi_seconds > 0")
	}
	if q.Position != "" {
		fmt.Fprintf(&b, " AND s.position::text = ANY (%s::text[])", args.add(positionMatches(q.Position)))
	}
	if q.Decision != "" {
		fmt.Fprintf(&b, " AND s.decision::text = %s", args.add(q.Decision))
	}
	if q.TeamID != 0 {
		fmt.Fprintf(&b, " AND s.team_id = %s", args.add(q.TeamID))
	}
	if q.OpponentID != 0 {
		fmt.Fprintf(&b, " AND %s = %s", oppTeamSQL, args.add(q.OpponentID))
	}
	switch q.Outcome {
	case ResultWin:
		fmt.Fprintf(&b, " AND %s > %s", ownScoreSQL, oppScoreSQL)
	case ResultLoss:
		fmt.Fprintf(&b, " AND %s < %s", ownScoreSQL, oppScoreSQL)
	case ResultTie:
		fmt.Fprintf(&b, " AND %s = %s", ownScoreSQL, oppScoreSQL)
	}
	if q.BeforeGameID != 0 {
		fmt.Fprintf(&b, " AND (g.game_date, g.id) < (SELECT game_date, id FROM games WHERE id = %s)",
			args.add(q.BeforeGameID))
	}
	return b.String()
}

// conditionsSQL is the conjunction of the query's conditions.
func conditionsSQL(q StatLineQuery, args *sqlArgs) string {
	parts := make([]string, len(q.Conditions))
	for i, c := range q.Conditions {
		parts[i] = fmt.Sprintf("%s %s %s", statDefs[c.Stat].expr, c.Op, args.add(c.Value))
	}
	return strings.Join(parts, " AND ")
}

// statLineJoins name the listed rows' player, team and opponent.
const statLineJoins = `LEFT JOIN players p ON p.id = s.player_id
LEFT JOIN season_teams ot ON ot.season = g.season AND ot.team_id = s.team_id
LEFT JOIN season_teams xt ON xt.season = g.season AND xt.team_id = ` + oppTeamSQL + `
`

// errUnknownGame is returned (wrapped) for a BeforeGameID naming no game.
var errUnknownGame = fmt.Errorf("%w: unknown game", ErrInvalidQuery)

// StatLines answers a stat line query.
func (s *PGStore) StatLines(ctx context.Context, q StatLineQuery) (StatLineAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return StatLineAnswer{}, err
	}
	a := StatLineAnswer{Version: StatLinesVersion}
	a.SearchedFrom, a.SearchedTo, a.UnsupportedSeasons = q.searchRange()
	if a.SearchedFrom == 0 {
		return a, nil
	}
	err = s.read(ctx, "stat lines", func(tx pgx.Tx) error {
		if err := checkGame(ctx, tx, q.BeforeGameID); err != nil {
			return err
		}
		if err := countStatLines(ctx, tx, q, &a); err != nil {
			return err
		}
		if err := readSearchedCutoff(ctx, tx, q.GameType, &a); err != nil {
			return err
		}
		return listStatLines(ctx, tx, q, &a)
	})
	if err != nil {
		return StatLineAnswer{}, err
	}
	if a.EligibleRows > 0 {
		a.Rarity = float64(a.Matches) / float64(a.EligibleRows)
	}
	a.Page.Total = a.Matches
	return a, nil
}

// checkGame refuses a game ID naming no game (0 is none).
func checkGame(ctx context.Context, tx pgx.Tx, id int64) error {
	if id == 0 {
		return nil
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM games WHERE id = $1)`, id).Scan(&exists); err != nil {
		return fmt.Errorf("check game %d: %w", id, err)
	}
	if !exists {
		return fmt.Errorf("%w %d", errUnknownGame, id)
	}
	return nil
}

// countStatLines counts the eligible rows and the matches.
func countStatLines(ctx context.Context, tx pgx.Tx, q StatLineQuery, a *StatLineAnswer) error {
	var args sqlArgs
	from := statLineFrom(q, a.SearchedFrom, a.SearchedTo, "", &args)
	sql := fmt.Sprintf("SELECT count(*), count(*) FILTER (WHERE %s) %s", conditionsSQL(q, &args), from)
	if err := tx.QueryRow(ctx, sql, args...).Scan(&a.EligibleRows, &a.Matches); err != nil {
		return fmt.Errorf("count stat lines: %w", err)
	}
	return nil
}

// searchedCutoffSQL is the latest final game date of game type $1 in
// seasons $2-$3, whatever the query's filters.
const searchedCutoffSQL = `
SELECT max(g.game_date) FROM games g WHERE ` + finalGameSQL + ` AND g.season BETWEEN $2 AND $3`

// readSearchedCutoff sets the answer's cutoff from the searched seasons.
func readSearchedCutoff(ctx context.Context, tx pgx.Tx, gameType GameType, a *StatLineAnswer) error {
	var cutoff *time.Time
	if err := tx.QueryRow(ctx, searchedCutoffSQL, string(gameType), a.SearchedFrom, a.SearchedTo).Scan(&cutoff); err != nil {
		return fmt.Errorf("read stat line cutoff: %w", err)
	}
	if cutoff != nil {
		a.Cutoff = *cutoff
	}
	return nil
}

// listStatLines lists the latest matches.
func listStatLines(ctx context.Context, tx pgx.Tx, q StatLineQuery, a *StatLineAnswer) error {
	var args sqlArgs
	from := statLineFrom(q, a.SearchedFrom, a.SearchedTo, statLineJoins, &args)
	names := StatNames(q.role())
	exprs := make([]string, len(names))
	for i, name := range names {
		exprs[i] = statDefs[name].expr
	}
	decision := "''"
	position := "'G'"
	if q.role() == RoleGoalie {
		decision = "COALESCE(s.decision::text, '')"
	} else {
		position = "s.position::text"
	}
	sql := fmt.Sprintf(`SELECT s.player_id, COALESCE(p.first_name || ' ' || p.last_name, ''), %s, g.id, g.game_date,
		g.season, s.team_id, COALESCE(ot.abbrev, ''), %s, COALESCE(xt.abbrev, ''), %s, %s, %s, ARRAY[%s]::int[]
		%s AND %s
		ORDER BY g.game_date DESC, g.id DESC, s.player_id LIMIT %s`,
		position, oppTeamSQL, ownScoreSQL, oppScoreSQL, decision, strings.Join(exprs, ", "),
		from, conditionsSQL(q, &args), args.add(q.Limit))
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return fmt.Errorf("list stat lines: %w", err)
	}
	a.Lines, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StatLine, error) {
		var l StatLine
		var values []int
		err := r.Scan(&l.PlayerID, &l.Name, &l.Position, &l.GameID, &l.Date, &l.Season, &l.TeamID, &l.Team,
			&l.OpponentID, &l.Opponent, &l.TeamScore, &l.OppScore, &l.Decision, &values)
		if err != nil {
			return l, err
		}
		if len(values) != len(names) {
			return l, errors.New("stat line values do not match the stats")
		}
		l.Result = teamResult(l.TeamScore, l.OppScore)
		l.Stats = make(map[string]int, len(names))
		for i, name := range names {
			l.Stats[name] = values[i]
		}
		return l, nil
	})
	if err != nil {
		return fmt.Errorf("list stat lines: %w", err)
	}
	return nil
}
