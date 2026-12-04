package player

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/sperano/nhl-api-go/nhl"

	"github.com/sperano/puckdb/internal/resource"
)

// seasonOverMonth is the month (UTC) by which a season's regular season and
// playoffs are over: a game log written from the 1st of that month of the
// season's end year is final. It is a fixed point of the season, not
// nhl.Current(), so it never freezes a log fetched mid-playoffs.
const seasonOverMonth = time.July

// gameLogCacheState is what the cache holds of one player's season game log.
type gameLogCacheState int

const (
	// gameLogAbsent: no cached log, it must be downloaded.
	gameLogAbsent gameLogCacheState = iota
	// gameLogCurrent: the cached log is used as is: GameLogMaxAge is zero,
	// the log is younger than GameLogMaxAge, or it is final (written once
	// its season was over).
	gameLogCurrent
	// gameLogStale: a log of a season not over when it was written, older
	// than GameLogMaxAge; it is downloaded again.
	gameLogStale
)

// cachedGameLogState tells whether the cached game log res can be used as
// is. A game log is the only source of game_skater_stats.power_play_points
// (and game-winning and overtime goals), and it grows with every game the
// player plays, so a log written before its season was over is downloaded
// again once older than GameLogMaxAge.
func (a *Activities) cachedGameLogState(ctx context.Context, res resource.PlayerGameLog) (gameLogCacheState, error) {
	info, err := resource.Stat(ctx, a.Storage, res)
	if errors.Is(err, os.ErrNotExist) {
		return gameLogAbsent, nil
	}
	if err != nil {
		return 0, fmt.Errorf("stat player %s game log: %w", res.PlayerID.String(), err)
	}
	written := info.ModTime()
	if a.GameLogMaxAge <= 0 || a.now().Sub(written) < a.GameLogMaxAge || !written.Before(seasonOver(res.Season)) {
		return gameLogCurrent, nil
	}
	return gameLogStale, nil
}

// seasonOver is the instant from which season's game logs no longer change.
func seasonOver(season nhl.Season) time.Time {
	return time.Date(season.EndYear(), seasonOverMonth, 1, 0, 0, 0, 0, time.UTC)
}
