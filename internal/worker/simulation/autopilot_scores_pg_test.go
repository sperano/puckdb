package simulation

import (
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	apGamePrevSeasonScored = 2023020002
	apGamePlayoffs         = 2024030001
	apOutsideGoals         = 9 // goals no season-to-date score may count
)

// The season-to-date score reads only the pool season's regular-season
// games strictly before the sim date: another season's, a playoff and
// today's goals and wins are all left out.
func TestLoadSeasonScoresReadsOnlyThisSeasonBeforeTheDay(t *testing.T) {
	t.Parallel()
	f := newAutopilotFixture(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		_, err := f.pool.Exec(ctx, sql, args...)
		require.NoError(t, err)
	}
	game := `INSERT INTO games (id, season, game_type, game_date, game_state, home_team_id, away_team_id)
		VALUES ($1, $2, $3::game_type, $4::date, 'OFF', $5, $6)`
	exec(game, apGamePrevSeasonScored, apPrevSeason, "regular_season", "2024-01-15", apTeamHome, apTeamIdle)
	exec(game, apGamePlayoffs, apSeason, "playoffs", "2024-10-05", apTeamHome, apTeamIdle)
	skater := `INSERT INTO game_skater_stats (game_id, player_id, team_id, is_home, sweater_number, position, goals, assists, power_play_points)
		VALUES ($1, $2, $3, true, 2, 'C', $4, $4, $4)`
	exec(skater, apGamePrevSeasonScored, apCenterHome, apTeamHome, apOutsideGoals)
	exec(skater, apGamePlayoffs, apCenterHome, apTeamHome, apOutsideGoals)
	exec(`UPDATE game_skater_stats SET goals = $2, assists = $2, power_play_points = $2 WHERE game_id = $1`,
		apGameToday, apOutsideGoals)

	scores, err := loadSeasonScores(ctx, sqlcdb.New(f.pool), apSeason, pgDate(t, apDay), []int64{
		apCenterHome, apCenterIdle, apDebutToday, apGoalieHome, apGoalieIdle,
	})
	require.NoError(t, err)
	assert.Equal(t, map[int64]int{
		apCenterHome: apSkaterGoals, // yesterday's goals only
		apCenterIdle: 0,             // today's points left out
		apGoalieHome: 1,             // yesterday's win
		apGoalieIdle: 0,             // today's win left out
	}, scores, "the debut's only game is today's: no score row")
}
