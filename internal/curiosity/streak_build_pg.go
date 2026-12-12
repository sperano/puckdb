package curiosity

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/sperano/puckdb/internal/playerfeature"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// streakClubGamesSQL lists one season and game type's final games once per
// club, with whether the club has a box-score row in it.
const streakClubGamesSQL = `
SELECT g.id, g.game_date, t.team_id,
       EXISTS (SELECT 1 FROM game_skater_stats s WHERE s.game_id = g.id AND s.team_id = t.team_id)
FROM games g CROSS JOIN LATERAL (VALUES (g.home_team_id), (g.away_team_id)) AS t(team_id)
WHERE g.season = $1 AND g.game_type = $2::game_type AND g.game_state IN ('OFF', 'FINAL')`

// streakRowsSQL lists the skater box-score rows of one season and game
// type's final games.
const streakRowsSQL = `
SELECT s.player_id, s.game_id, g.game_date, s.team_id, s.position::text, s.goals, s.assists, s.points
FROM game_skater_stats s JOIN games g ON g.id = s.game_id
WHERE g.season = $1 AND g.game_type = $2::game_type AND g.game_state IN ('OFF', 'FINAL')`

// StreakBuild describes one stored build of a season and game type.
type StreakBuild struct {
	Season        int
	GameType      GameType
	InputRevision int64
	// Cutoff is the latest final game date read; zero without games.
	Cutoff     time.Time
	FinalGames int
	// GamesWithoutBoxScore counts the final games where at least one club
	// has no box-score row (its streaks are censored there).
	GamesWithoutBoxScore int
	SeasonOpen           bool
	Streaks              int
	BuiltAt              time.Time
	// Superseded is true when a build of a newer input revision was
	// already stored: this one was not saved.
	Superseded bool
}

// RefreshStreaks rebuilds the stored player streaks of a season, both game
// types, each from one database snapshot; each game type's build replaces
// its previous build in its own transaction (a corrected box score leaves
// no stale streak).
// Repeating it is harmless.
func (s *PGStore) RefreshStreaks(ctx context.Context, season int) ([]StreakBuild, error) {
	if !ValidSeason(season) {
		return nil, fmt.Errorf("%w: season %d is not a season ID such as 20242025", ErrInvalidQuery, season)
	}
	builds := make([]StreakBuild, 0, len(GameTypes))
	for _, gameType := range GameTypes {
		build, err := s.refreshStreaks(ctx, season, gameType)
		if err != nil {
			return nil, err
		}
		builds = append(builds, build)
	}
	return builds, nil
}

// refreshStreaks rebuilds one season and game type.
func (s *PGStore) refreshStreaks(ctx context.Context, season int, gameType GameType) (StreakBuild, error) {
	in := streakInput{Season: season, GameType: gameType}
	build := StreakBuild{Season: season, GameType: gameType}
	err := s.read(ctx, "streak input", func(tx pgx.Tx) error {
		var err error
		if in.ClubGames, err = loadClubGames(ctx, tx, season, gameType); err != nil {
			return err
		}
		if in.Rows, err = loadSkaterRows(ctx, tx, season, gameType); err != nil {
			return err
		}
		if build.InputRevision, _, err = playerfeature.ReadInputRevision(ctx, sqlcdb.New(tx), season); err != nil {
			return err
		}
		if season == CurrentSeason(s.today()) {
			in.SeasonOpen, err = seasonOpen(ctx, tx, season, gameType)
		}
		return err
	})
	if err != nil {
		return StreakBuild{}, err
	}
	describeBuild(&build, in)
	build.BuiltAt = s.today()
	streaks := computePlayerStreaks(in)
	build.Streaks = len(streaks)
	saved, err := s.saveStreaks(ctx, build, streaks)
	if err != nil {
		return StreakBuild{}, err
	}
	build.Superseded = !saved
	return build, nil
}

// describeBuild counts a build's games and cutoff.
func describeBuild(b *StreakBuild, in streakInput) {
	b.SeasonOpen = in.SeasonOpen
	missing := map[int64]bool{}
	seen := map[int64]bool{}
	for _, g := range in.ClubGames {
		seen[g.GameID] = true
		missing[g.GameID] = missing[g.GameID] || !g.HasBoxScore
		if g.Date.After(b.Cutoff) {
			b.Cutoff = g.Date
		}
	}
	b.FinalGames = len(seen)
	for id := range seen {
		if missing[id] {
			b.GamesWithoutBoxScore++
		}
	}
}

func loadClubGames(ctx context.Context, tx pgx.Tx, season int, gameType GameType) ([]clubGame, error) {
	rows, err := tx.Query(ctx, streakClubGamesSQL, season, string(gameType))
	if err != nil {
		return nil, fmt.Errorf("list club games: %w", err)
	}
	games, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (clubGame, error) {
		var g clubGame
		err := r.Scan(&g.GameID, &g.Date, &g.TeamID, &g.HasBoxScore)
		return g, err
	})
	if err != nil {
		return nil, fmt.Errorf("list club games: %w", err)
	}
	return games, nil
}

func loadSkaterRows(ctx context.Context, tx pgx.Tx, season int, gameType GameType) ([]skaterRow, error) {
	rows, err := tx.Query(ctx, streakRowsSQL, season, string(gameType))
	if err != nil {
		return nil, fmt.Errorf("list skater rows: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (skaterRow, error) {
		var s skaterRow
		err := r.Scan(&s.PlayerID, &s.GameID, &s.Date, &s.TeamID, &s.Position, &s.Goals, &s.Assists, &s.Points)
		return s, err
	})
	if err != nil {
		return nil, fmt.Errorf("list skater rows: %w", err)
	}
	return out, nil
}

// lockBuildSQL takes the transaction advisory lock of one season and game
// type's build. It serializes two saves even before any build of them is
// stored, when no row exists for a row lock to take.
const lockBuildSQL = `
SELECT pg_advisory_xact_lock(hashtextextended('curiosity-streak-build:' || $1::int::text || ':' || $2::text, 0))`

// storedRevisionSQL reads a season and game type's stored build's input
// revision; run under lockBuildSQL's lock.
const storedRevisionSQL = `
SELECT input_revision FROM curiosity_streak_builds WHERE season = $1 AND game_type = $2::game_type`

// lockBuild takes the save lock of one season and game type's build until
// tx ends.
func lockBuild(ctx context.Context, tx pgx.Tx, season int, gameType GameType) error {
	if _, err := tx.Exec(ctx, lockBuildSQL, season, string(gameType)); err != nil {
		return fmt.Errorf("lock build: %w", err)
	}
	return nil
}

// errSuperseded rolls back the save of a build older than the stored one.
var errSuperseded = errors.New("a build of a newer input revision is stored")

// upsertBuildSQL records a build.
const upsertBuildSQL = `
INSERT INTO curiosity_streak_builds
  (season, game_type, definitions_version, input_revision, cutoff, final_games, games_without_box_score,
   season_open, built_at)
VALUES ($1, $2::game_type, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (season, game_type) DO UPDATE SET
  definitions_version = EXCLUDED.definitions_version, input_revision = EXCLUDED.input_revision,
  cutoff = EXCLUDED.cutoff, final_games = EXCLUDED.final_games,
  games_without_box_score = EXCLUDED.games_without_box_score, season_open = EXCLUDED.season_open,
  built_at = EXCLUDED.built_at`

// saveStreaks replaces one season and game type's build and streaks,
// unless the stored build read a newer input revision (a refresh that read
// its input later, after an import, saved first): then it saves nothing
// and reports false.
func (s *PGStore) saveStreaks(ctx context.Context, b StreakBuild, streaks []PlayerStreak) (bool, error) {
	err := pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{}, func(tx pgx.Tx) error {
		if err := lockBuild(ctx, tx, b.Season, b.GameType); err != nil {
			return err
		}
		var stored int64
		err := tx.QueryRow(ctx, storedRevisionSQL, b.Season, string(b.GameType)).Scan(&stored)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return fmt.Errorf("read stored build: %w", err)
		case stored > b.InputRevision:
			return errSuperseded
		}
		var cutoff *time.Time
		if !b.Cutoff.IsZero() {
			cutoff = &b.Cutoff
		}
		if _, err := tx.Exec(ctx, upsertBuildSQL, b.Season, string(b.GameType), StreaksVersion, b.InputRevision,
			cutoff, b.FinalGames, b.GamesWithoutBoxScore, b.SeasonOpen, b.BuiltAt); err != nil {
			return fmt.Errorf("record build: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM curiosity_player_streaks WHERE season = $1 AND game_type = $2::game_type`,
			b.Season, string(b.GameType)); err != nil {
			return fmt.Errorf("delete streaks: %w", err)
		}
		_, err = tx.CopyFrom(ctx, pgx.Identifier{"curiosity_player_streaks"}, streakColumns,
			pgx.CopyFromSlice(len(streaks), func(i int) ([]any, error) { return streakValues(streaks[i]), nil }))
		if err != nil {
			return fmt.Errorf("insert streaks: %w", err)
		}
		return nil
	})
	if errors.Is(err, errSuperseded) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("save streaks of %d %s: %w", b.Season, b.GameType, err)
	}
	return true, nil
}

// streakColumns are the columns streakValues fills.
var streakColumns = []string{
	"season", "game_type", "kind", "player_id", "start_game_id", "end_game_id", "start_date", "end_date",
	"games", "stat_total", "position", "team_ids", "censored", "active",
}

func streakValues(s PlayerStreak) []any {
	return []any{
		s.Season, string(s.GameType), string(s.Kind), s.PlayerID, s.StartGameID, s.EndGameID, s.StartDate,
		s.EndDate, s.Games, s.StatTotal, s.Position, s.TeamIDs, s.Censored, s.Active,
	}
}
