package curiosity

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PGStore answers the families from PostgreSQL. The on-demand families read
// in one repeatable-read snapshot per answer; player streaks are read from
// the tables RefreshStreaks materializes.
type PGStore struct {
	pool *pgxpool.Pool
	// now is the clock (open seasons, build times); nil means time.Now.
	now func() time.Time
}

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// readSnapshot reads every query of one answer from one database snapshot,
// so a concurrent import cannot mix two moments.
var readSnapshot = pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}

// read runs fn in a read snapshot.
func (s *PGStore) read(ctx context.Context, what string, fn func(pgx.Tx) error) error {
	if err := pgx.BeginTxFunc(ctx, s.pool, readSnapshot, fn); err != nil {
		return fmt.Errorf("read %s: %w", what, err)
	}
	return nil
}

// scopeGamesSQL selects the final games of a scope ($1 game type, $2 and $3
// the season range) with their teams' season abbreviations; $4, when not
// zero, keeps only one team's games.
const scopeGamesSQL = `
SELECT g.id, g.season, g.game_date, g.period_type::text,
       g.home_team_id, COALESCE(ht.abbrev, ''), g.home_team_score, g.home_team_sog,
       g.away_team_id, COALESCE(at.abbrev, ''), g.away_team_score, g.away_team_sog
FROM games g
LEFT JOIN season_teams ht ON ht.season = g.season AND ht.team_id = g.home_team_id
LEFT JOIN season_teams at ON at.season = g.season AND at.team_id = g.away_team_id
WHERE ` + scopeFilterSQL

// scopeFilterSQL keeps the games g of a scope: final games of game type $1
// in seasons $2 to $3, and only team $4's when $4 is not zero.
const scopeFilterSQL = `g.game_type = $1::game_type AND g.season BETWEEN $2 AND $3
  AND g.game_state IN ('OFF', 'FINAL')
  AND ($4::bigint = 0 OR $4 IN (g.home_team_id, g.away_team_id))`

// scopeGame is one row of scopeGamesSQL.
type scopeGame struct {
	ID       int64
	Season   int
	Date     time.Time
	Decision Decision
	Home     gameSide
	Away     gameSide
}

// gameSide is one team of a scope game.
type gameSide struct {
	TeamID int64
	Abbrev string
	Score  int
	Shots  int
}

// scanScopeGame scans one scopeGamesSQL row.
func scanScopeGame(rows pgx.CollectableRow) (scopeGame, error) {
	var g scopeGame
	var decision string
	err := rows.Scan(&g.ID, &g.Season, &g.Date, &decision,
		&g.Home.TeamID, &g.Home.Abbrev, &g.Home.Score, &g.Home.Shots,
		&g.Away.TeamID, &g.Away.Abbrev, &g.Away.Score, &g.Away.Shots)
	g.Decision = Decision(decision)
	return g, err
}

// loadScopeGames reads the scope's final games ordered by date and ID.
func loadScopeGames(ctx context.Context, tx pgx.Tx, scope Scope, teamID int64) ([]scopeGame, error) {
	rows, err := tx.Query(ctx, scopeGamesSQL+` ORDER BY g.game_date, g.id`,
		string(scope.GameType), scope.FromSeason, scope.ToSeason, teamID)
	if err != nil {
		return nil, fmt.Errorf("list games: %w", err)
	}
	games, err := pgx.CollectRows(rows, scanScopeGame)
	if err != nil {
		return nil, fmt.Errorf("list games: %w", err)
	}
	return games, nil
}
