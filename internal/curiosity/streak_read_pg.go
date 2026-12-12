package curiosity

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// Positions are the box-score positions a query may filter on; F selects
// every forward (positionMatches).
var Positions = []string{"C", "LW", "RW", "F", "D"}

// forwardPositions are the stored positions position F selects: C, LW and
// RW, and players stored as F (no specific forward position).
var forwardPositions = []string{"C", "LW", "RW", "F"}

// positionMatches lists the stored positions a query's position selects:
// none for any position, every forward for F, else the position itself.
func positionMatches(position string) []string {
	switch position {
	case "":
		return []string{}
	case "F":
		return forwardPositions
	default:
		return []string{position}
	}
}

// validPosition refuses an unknown position; empty means any.
func validPosition(position string) error {
	if position == "" {
		return nil
	}
	if slices.Contains(Positions, position) {
		return nil
	}
	return fmt.Errorf("%w: position %q is not one of %v", ErrInvalidQuery, position, Positions)
}

// PlayerStreakQuery asks for the longest stored player streaks.
type PlayerStreakQuery struct {
	Scope
	Kind StreakKind
	// PlayerID, Position (of the streak's first game) and TeamID (a club of
	// the streak), when set, filter the streaks.
	PlayerID int64
	Position string
	TeamID   int64
	// IncludeOpen lists censored and active streaks, which are otherwise
	// left out (counted in OpenLeftOut).
	IncludeOpen bool
	Limit       int
}

func (q PlayerStreakQuery) normalize() (PlayerStreakQuery, error) {
	if err := q.Scope.Validate(); err != nil {
		return q, err
	}
	if err := validStreakKind(q.Kind); err != nil {
		return q, err
	}
	if err := validPosition(q.Position); err != nil {
		return q, err
	}
	var err error
	q.Limit, err = normalizeLimit(q.Limit)
	return q, err
}

// PlayerStreakAnswer lists the longest stored player streaks.
type PlayerStreakAnswer struct {
	Version  string
	Coverage Coverage
	// Unbuilt are the scope's seasons with final games but no build of the
	// current definitions; Stale the seasons an import changed since their
	// build. Both are reported, never read as "no streak".
	Unbuilt []int
	Stale   []int
	Streaks []PlayerStreak
	Page    Page
	// OpenLeftOut counts the censored or active streaks not listed.
	OpenLeftOut int
}

// buildsSQL reads the builds of the scope with the seasons' current input
// revisions.
const buildsSQL = `
SELECT b.season, b.definitions_version, b.input_revision, COALESCE(r.revision, 0), b.cutoff,
       b.final_games, b.games_without_box_score
FROM curiosity_streak_builds b
LEFT JOIN player_feature_input_revisions r ON r.season = b.season
WHERE b.game_type = $1::game_type AND b.season BETWEEN $2 AND $3`

// scopeSeasonsSQL lists the scope's seasons with final games.
const scopeSeasonsSQL = `
SELECT DISTINCT season FROM games
WHERE game_type = $1::game_type AND season BETWEEN $2 AND $3 AND game_state IN ('OFF', 'FINAL')`

// streakFilterSQL keeps the stored streaks of a query: $1 game type, $2-$3
// seasons, $4 kind, $5 player, $6 position, $7 club, of a current build.
const streakFilterSQL = `
FROM curiosity_player_streaks st
JOIN curiosity_streak_builds b ON b.season = st.season AND b.game_type = st.game_type
LEFT JOIN players p ON p.id = st.player_id
WHERE st.game_type = $1::game_type AND st.season BETWEEN $2 AND $3 AND st.kind = $4
  AND b.definitions_version = '` + StreaksVersion + `'
  AND ($5::bigint = 0 OR st.player_id = $5) AND (cardinality($6::text[]) = 0 OR st.position::text = ANY ($6::text[]))
  AND ($7::bigint = 0 OR $7 = ANY (st.team_ids))`

// openFilterSQL leaves out the censored and active streaks unless $8.
const openFilterSQL = ` AND ($8::boolean OR NOT (st.censored OR st.active))`

// streakListSQL lists the ranked streaks, at most $9.
const streakListSQL = `
SELECT st.season, st.kind, st.player_id, COALESCE(p.first_name || ' ' || p.last_name, ''), st.position::text,
       st.start_game_id, st.end_game_id, st.start_date, st.end_date, st.games, st.stat_total, st.team_ids,
       st.censored, st.active
` + streakFilterSQL + openFilterSQL + `
ORDER BY st.games DESC, st.start_date, st.player_id
LIMIT $9`

// streakCountsSQL counts the listed streaks, the open ones left out, and
// those of length $9 (the last listed one's).
const streakCountsSQL = `
SELECT count(*) FILTER (WHERE $8::boolean OR NOT (st.censored OR st.active)),
       count(*) FILTER (WHERE NOT $8::boolean AND (st.censored OR st.active)),
       count(*) FILTER (WHERE ($8::boolean OR NOT (st.censored OR st.active)) AND st.games = $9)
` + streakFilterSQL

// PlayerStreaks answers a player streak query from the stored builds.
func (s *PGStore) PlayerStreaks(ctx context.Context, q PlayerStreakQuery) (PlayerStreakAnswer, error) {
	q, err := q.normalize()
	if err != nil {
		return PlayerStreakAnswer{}, err
	}
	answer := PlayerStreakAnswer{Version: StreaksVersion}
	err = s.read(ctx, "player streaks", func(tx pgx.Tx) error {
		if err := readBuildCoverage(ctx, tx, q.Scope, &answer); err != nil {
			return err
		}
		return readStreaks(ctx, tx, q, &answer)
	})
	if err != nil {
		return PlayerStreakAnswer{}, err
	}
	return answer, nil
}

// readBuildCoverage fills the coverage from the builds.
func readBuildCoverage(ctx context.Context, tx pgx.Tx, scope Scope, a *PlayerStreakAnswer) error {
	args := []any{string(scope.GameType), scope.FromSeason, scope.ToSeason}
	rows, err := tx.Query(ctx, scopeSeasonsSQL, args...)
	if err != nil {
		return fmt.Errorf("list seasons: %w", err)
	}
	seasons, err := pgx.CollectRows(rows, pgx.RowTo[int])
	if err != nil {
		return fmt.Errorf("list seasons: %w", err)
	}
	built := map[int]bool{}
	rows, err = tx.Query(ctx, buildsSQL, args...)
	if err != nil {
		return fmt.Errorf("list builds: %w", err)
	}
	defer rows.Close()
	excluded := 0
	for rows.Next() {
		var season, final, missing int
		var version string
		var revision, current int64
		var cutoff *time.Time
		if err := rows.Scan(&season, &version, &revision, &current, &cutoff, &final, &missing); err != nil {
			return fmt.Errorf("scan build: %w", err)
		}
		if version != StreaksVersion {
			continue
		}
		built[season] = true
		if revision < current {
			a.Stale = append(a.Stale, season)
		}
		if cutoff != nil && cutoff.After(a.Coverage.Cutoff) {
			a.Coverage.Cutoff = *cutoff
		}
		a.Coverage.FinalGames += final
		a.Coverage.EligibleGames += final - missing
		excluded += missing
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("list builds: %w", err)
	}
	if excluded > 0 {
		a.Coverage.Excluded = []Exclusion{{Reason: ExcludedNoBoxScore, Games: excluded}}
	}
	for _, season := range seasons {
		if !built[season] {
			a.Unbuilt = append(a.Unbuilt, season)
		}
	}
	sort.Ints(a.Unbuilt)
	sort.Ints(a.Stale)
	return nil
}

// readStreaks lists the ranked streaks and counts the rest.
func readStreaks(ctx context.Context, tx pgx.Tx, q PlayerStreakQuery, a *PlayerStreakAnswer) error {
	args := []any{string(q.GameType), q.FromSeason, q.ToSeason, string(q.Kind), q.PlayerID, positionMatches(q.Position),
		q.TeamID, q.IncludeOpen, q.Limit}
	rows, err := tx.Query(ctx, streakListSQL, args...)
	if err != nil {
		return fmt.Errorf("list streaks: %w", err)
	}
	a.Streaks, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (PlayerStreak, error) {
		st := PlayerStreak{GameType: q.GameType}
		err := r.Scan(&st.Season, &st.Kind, &st.PlayerID, &st.Name, &st.Position, &st.StartGameID, &st.EndGameID,
			&st.StartDate, &st.EndDate, &st.Games, &st.StatTotal, &st.TeamIDs, &st.Censored, &st.Active)
		return st, err
	})
	if err != nil {
		return fmt.Errorf("list streaks: %w", err)
	}
	lastGames := 0
	if len(a.Streaks) > 0 {
		lastGames = a.Streaks[len(a.Streaks)-1].Games
	}
	args[len(args)-1] = lastGames
	var atLast int
	if err := tx.QueryRow(ctx, streakCountsSQL, args...).Scan(&a.Page.Total, &a.OpenLeftOut, &atLast); err != nil {
		return fmt.Errorf("count streaks: %w", err)
	}
	listedAtLast := 0
	for _, st := range a.Streaks {
		if st.Games == lastGames {
			listedAtLast++
		}
	}
	a.Page.MoreAtLastRank = atLast - listedAtLast
	ranks := competitionRanks(len(a.Streaks), func(i, j int) bool { return a.Streaks[i].Games == a.Streaks[j].Games })
	for i := range a.Streaks {
		a.Streaks[i].Rank = ranks[i]
	}
	return nil
}
