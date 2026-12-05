package nhl

import (
	"context"
	"errors"
	"fmt"
	"time"

	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"go.temporal.io/sdk/activity"
)

// ImportPlayerGameLogsBatchInput contains parameters for importing player game logs.
type ImportPlayerGameLogsBatchInput struct {
	Season    nhlapi.Season `json:"season"`
	PlayerIDs []int64       `json:"playerIDs"`
	// Playoffs imports the players' playoff game logs instead of their
	// regular-season ones.
	Playoffs bool `json:"playoffs,omitempty"`
}

// gameType is the game type of the logs the batch imports.
func (in ImportPlayerGameLogsBatchInput) gameType() nhlapi.GameType {
	if in.Playoffs {
		return nhlapi.GameTypePlayoffs
	}
	return nhlapi.GameTypeRegularSeason
}

// ImportPlayerGameLogsBatchResult contains results of importing player game logs.
type ImportPlayerGameLogsBatchResult struct {
	PlayersProcessed int `json:"playersProcessed"`
	// PlayersWithoutLog counts the batch's players with no cached game log
	// of the batch's game type; PlayersUnreadable those whose log failed to
	// read. Neither is imported, and neither is an error.
	PlayersWithoutLog int               `json:"playersWithoutLog,omitempty"`
	PlayersUnreadable int               `json:"playersUnreadable,omitempty"`
	GamesUpdated      int               `json:"gamesUpdated"`
	Origins           core.OriginCounts `json:"origins"`
}

// ImportPlayerGameLogsBatch imports game log stats (PPP, GWG, OT goals) for a
// batch of players, from their regular-season or (input.Playoffs) playoff
// game logs. These stats are available in the player game log API but not in
// boxscores.
func (a *ImportActivities) ImportPlayerGameLogsBatch(ctx context.Context, input ImportPlayerGameLogsBatchInput) (*ImportPlayerGameLogsBatchResult, error) {
	defer metrics.TrackActivityDuration("ImportPlayerGameLogsBatch")()

	logger := activity.GetLogger(ctx)
	result := &ImportPlayerGameLogsBatchResult{Origins: core.OriginCounts{}}

	for _, playerID := range input.PlayerIDs {
		gameLogRes := resource.PlayerGameLog{
			PlayerID: nhlapi.NewPlayerID(playerID),
			Season:   input.Season,
			GameType: input.gameType(),
		}

		if !resource.Exists(ctx, a.Storage, gameLogRes) {
			result.PlayersWithoutLog++
			continue
		}

		gameLog, origin, err := a.GobCache.ReadParsedCached(ctx, a.Storage, gameLogRes)
		if err != nil {
			logger.Warn("Failed to read player game log", "error", err, "player_id", playerID)
			result.PlayersUnreadable++
			continue
		}
		result.Origins.Record(origin)

		updated, err := importPlayerGameLog(ctx, a.Queries, playerID, gameLog)
		result.GamesUpdated += updated
		if err != nil {
			err = fmt.Errorf("import game log for player %d: %w", playerID, err)
			return result, errors.Join(err, a.markGameLogFeatureInputs(ctx, input, result))
		}
		result.PlayersProcessed++
	}
	if err := a.markGameLogFeatureInputs(ctx, input, result); err != nil {
		return result, err
	}

	logger.Info("Imported player game logs batch",
		"playoffs", input.Playoffs,
		"players", result.PlayersProcessed,
		"without_log", result.PlayersWithoutLog,
		"unreadable", result.PlayersUnreadable,
		"games", result.GamesUpdated)

	return result, nil
}

// markGameLogFeatureInputs marks the season's player feature inputs changed
// after a regular-season batch updated a game row (power-play points are a
// feature input); playoff logs feed no feature.
func (a *ImportActivities) markGameLogFeatureInputs(ctx context.Context, input ImportPlayerGameLogsBatchInput,
	result *ImportPlayerGameLogsBatchResult) error {
	if input.Playoffs || result.GamesUpdated == 0 {
		return nil
	}
	if err := a.markFeatureInputs(ctx, input.Season.ID()); err != nil {
		return fmt.Errorf("mark player feature inputs of season %d changed: %w", input.Season.ID(), err)
	}
	return nil
}

// importPlayerGameLog updates game stats for a single player from their game log.
func importPlayerGameLog(ctx context.Context, queries PlayerGameLogUpdater, playerID int64, gameLog *nhlapi.PlayerGameLog) (int, error) {
	updated := 0
	for _, entry := range gameLog.GameLog {
		ppp := int16(entry.PowerPlayPoints)
		var gwg, otg int16
		if entry.GameWinningGoals != nil {
			gwg = int16(*entry.GameWinningGoals)
		}
		if entry.OTGoals != nil {
			otg = int16(*entry.OTGoals)
		}

		if ppp == 0 && gwg == 0 && otg == 0 {
			continue
		}

		if err := queries.UpdateSkaterGameLogStats(ctx, sqlcdb.UpdateSkaterGameLogStatsParams{
			GameID:           int64(entry.GameID),
			PlayerID:         playerID,
			PowerPlayPoints:  ppp,
			GameWinningGoals: gwg,
			OtGoals:          otg,
		}); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}

// CollectSeasonSkatersInput contains parameters for the CollectSeasonSkaters activity.
type CollectSeasonSkatersInput struct {
	Season  nhlapi.SeasonInfo
	EndDate time.Time // Pre-computed by workflow using workflow.Now() for determinism
}

// collectPlayerIDs extracts unique skater player IDs from a boxscore.
func collectPlayerIDs(b *nhlapi.Boxscore, seen map[int64]struct{}) {
	for _, teams := range []nhlapi.TeamPlayerStats{b.PlayerByGameStats.AwayTeam, b.PlayerByGameStats.HomeTeam} {
		for _, s := range teams.Forwards {
			seen[int64(s.PlayerID)] = struct{}{}
		}
		for _, s := range teams.Defense {
			seen[int64(s.PlayerID)] = struct{}{}
		}
	}
}

// featureInputMarkTimeout bounds markFeatureInputs, which ignores the
// activity's cancellation: a stalled database must not hold the activity
// (and a worker shutdown) forever. The bump is a single-row write.
const featureInputMarkTimeout = 30 * time.Second

// markFeatureInputs bumps the season's player feature input revision. It
// runs after rows were written, so it outlives the activity's cancellation
// (a cancelled mark would leave the season's snapshot fresh over changed
// rows), within featureInputMarkTimeout.
func (a *ImportActivities) markFeatureInputs(ctx context.Context, season int) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), featureInputMarkTimeout)
	defer cancel()
	return a.FeatureInputs.BumpPlayerFeatureInputRevision(ctx, int32(season))
}
