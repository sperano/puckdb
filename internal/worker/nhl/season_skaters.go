package nhl

import (
	"context"
	"slices"
	"time"

	"github.com/rs/zerolog/log"
	nhlapi "github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/metrics"
	"github.com/sperano/puckdb/internal/resource"
	"go.temporal.io/sdk/activity"
)

// SeasonSkaterManifest is the one list of skaters whose game logs
// ImportPlayerLogsWorkflow imports for a season: the parent sizes the
// season's bar from PlayerIDs and passes the same IDs to the season's child,
// so both count the same unique players. The other fields report the cached
// files the scan could not use, so a season built from an incomplete cache
// says so instead of completing silently.
type SeasonSkaterManifest struct {
	// PlayerIDs are the unique skaters (forwards and defensemen, no goalies)
	// of the season's final, non-preseason boxscores, ascending.
	PlayerIDs []int64 `json:"playerIDs"`
	// UnreadableSchedules counts the cached daily schedules that failed to
	// read; their games are not scanned.
	UnreadableSchedules int `json:"unreadableSchedules,omitempty"`
	// MissingBoxscores counts the final games whose boxscore is not cached.
	MissingBoxscores int `json:"missingBoxscores,omitempty"`
	// UnreadableBoxscores counts the cached boxscores that failed to read.
	UnreadableBoxscores int `json:"unreadableBoxscores,omitempty"`
	// Playoffs lists the season's playoff skaters, whose playoff game logs
	// are imported besides the regular-season logs of PlayerIDs.
	Playoffs PlayoffSkaters `json:"playoffs"`
}

// Incomplete reports whether the scan skipped any schedule or boxscore,
// regular-season or playoff.
func (m SeasonSkaterManifest) Incomplete() bool {
	return m.UnreadableSchedules > 0 || m.MissingBoxscores > 0 || m.UnreadableBoxscores > 0 ||
		m.Playoffs.Incomplete()
}

// PlayoffSkaters is a season's playoff skater list, built from the final
// playoff games of the cached club schedules (the playoff fetch's source):
// the players whose playoff game logs the player-logs fetch downloads and
// the import reads. The other fields report the cached files the scan could
// not use.
type PlayoffSkaters struct {
	// PlayerIDs are the unique skaters of the season's final playoff
	// boxscores, ascending; empty for a season without playoff games.
	PlayerIDs []int64 `json:"playerIDs"`
	// UnreadableSchedules reports that the club schedules could not be
	// listed or read, so no playoff game was scanned.
	UnreadableSchedules bool `json:"unreadableSchedules,omitempty"`
	// MissingBoxscores counts the final playoff games whose boxscore is not cached.
	MissingBoxscores int `json:"missingBoxscores,omitempty"`
	// UnreadableBoxscores counts the cached playoff boxscores that failed to read.
	UnreadableBoxscores int `json:"unreadableBoxscores,omitempty"`
}

// Incomplete reports whether the playoff scan skipped any file.
func (p PlayoffSkaters) Incomplete() bool {
	return p.UnreadableSchedules || p.MissingBoxscores > 0 || p.UnreadableBoxscores > 0
}

// CollectPlayoffSkatersInput names the season whose playoff skaters
// CollectPlayoffSkaters lists.
type CollectPlayoffSkatersInput struct {
	StartYear int `json:"startYear"`
}

// CollectSeasonSkaters scans the season's cached daily schedules and
// boxscores, from the season start through input.EndDate, and returns the
// season's SeasonSkaterManifest. Its Playoffs lists the season's playoff
// skaters from the cached club schedules and playoff boxscores (not bound by
// input.EndDate), as CollectPlayoffSkaters does. A cancelled scan returns the
// context's error, never a partial manifest.
func (a *ImportActivities) CollectSeasonSkaters(ctx context.Context, input CollectSeasonSkatersInput) (SeasonSkaterManifest, error) {
	defer metrics.TrackActivityDuration("CollectSeasonSkaters")()

	var manifest SeasonSkaterManifest
	seen := make(map[int64]struct{})
	for d := input.Season.StandingsStart.Time; !d.After(input.EndDate); d = d.AddDate(0, 0, 1) {
		if err := ctx.Err(); err != nil {
			return SeasonSkaterManifest{}, err
		}
		a.collectDaySkaters(ctx, d, seen, &manifest)
		activity.RecordHeartbeat(ctx, d.Format(config.DateFormat))
	}

	manifest.PlayerIDs = sortedIDs(seen)
	manifest.Playoffs = a.collectPlayoffSkaters(ctx, input.Season.ID.StartYear())
	if err := ctx.Err(); err != nil {
		return SeasonSkaterManifest{}, err
	}
	return manifest, nil
}

// CollectPlayoffSkaters lists the season's playoff skaters from the cached
// club schedules and playoff boxscores, for the player-logs fetch.
func (a *ImportActivities) CollectPlayoffSkaters(ctx context.Context, input CollectPlayoffSkatersInput) (PlayoffSkaters, error) {
	defer metrics.TrackActivityDuration("CollectPlayoffSkaters")()
	skaters := a.collectPlayoffSkaters(ctx, input.StartYear)
	return skaters, ctx.Err()
}

// collectPlayoffSkaters scans the final playoff games of the season's
// cached club schedules. Club schedules that cannot be listed or read (a
// season whose playoff fetch never ran) are reported, not an error: the
// regular-season logs still import.
func (a *ImportActivities) collectPlayoffSkaters(ctx context.Context, startYear int) PlayoffSkaters {
	var skaters PlayoffSkaters
	games, err := collectPlayoffGames(ctx, a.Storage, a.GobCache, startYear)
	if err != nil {
		log.Warn().Err(err).Int("start_year", startYear).Msg("Club schedules unreadable; no playoff skaters listed")
		skaters.UnreadableSchedules = true
		return skaters
	}
	seen := make(map[int64]struct{})
	for _, game := range games {
		if ctx.Err() != nil {
			break
		}
		boxscore, ok := a.readSkaterBoxscore(ctx, resource.Boxscore{Date: game.Date, GameID: game.ID},
			&skaters.MissingBoxscores, &skaters.UnreadableBoxscores)
		if ok {
			collectPlayerIDs(boxscore, seen)
		}
		activity.RecordHeartbeat(ctx, game.ID.String())
	}
	skaters.PlayerIDs = sortedIDs(seen)
	return skaters
}

// sortedIDs returns the IDs of seen, ascending; nil when seen is empty.
func sortedIDs(seen map[int64]struct{}) []int64 {
	if len(seen) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// readSkaterBoxscore reads a final game's cached boxscore for a skater scan,
// counting it in missing or unreadable when it cannot be used.
func (a *ImportActivities) readSkaterBoxscore(ctx context.Context, res resource.Boxscore, missing, unreadable *int) (*nhlapi.Boxscore, bool) {
	if !resource.Exists(ctx, a.Storage, res) {
		log.Warn().Str("path", res.Path()).Msg("Final game has no cached boxscore; its skaters are not listed")
		*missing++
		return nil, false
	}
	boxscore, _, err := a.GobCache.ReadParsedCached(ctx, a.Storage, res)
	if err != nil {
		log.Warn().Err(err).Str("path", res.Path()).Msg("Unreadable boxscore; its skaters are not listed")
		*unreadable++
		return nil, false
	}
	return boxscore, true
}

// collectDaySkaters adds the skaters of one day's final, non-preseason
// boxscores to seen and counts the files it could not use in manifest.
func (a *ImportActivities) collectDaySkaters(ctx context.Context, day time.Time, seen map[int64]struct{}, manifest *SeasonSkaterManifest) {
	scheduleRes := resource.DailySchedule{Date: day}
	if !resource.Exists(ctx, a.Storage, scheduleRes) {
		return
	}
	schedule, _, err := a.GobCache.ReadParsedCached(ctx, a.Storage, scheduleRes)
	if err != nil {
		log.Warn().Err(err).Str("path", scheduleRes.Path()).Msg("Unreadable daily schedule; its games are not scanned for skaters")
		manifest.UnreadableSchedules++
		return
	}

	for _, game := range schedule.Games {
		if shouldSkipGame(game) {
			continue
		}
		boxscore, ok := a.readSkaterBoxscore(ctx, resource.Boxscore{Date: day, GameID: game.ID},
			&manifest.MissingBoxscores, &manifest.UnreadableBoxscores)
		if ok {
			collectPlayerIDs(boxscore, seen)
		}
	}
}
