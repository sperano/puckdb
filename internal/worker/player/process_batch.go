package player

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/rs/zerolog/log"
	"github.com/sperano/nhl-api-go/nhl"
	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/matching"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/sperano/puckdb/internal/worker/shared"
)

const yahooPlayerBaseURL = "https://sports.yahoo.com/nhl/players/"

// PlayerUpserter is the interface for database operations needed by player import.
type PlayerUpserter interface {
	UpsertPlayer(ctx context.Context, arg sqlcdb.UpsertPlayerParams) error
	ClearConflictingYahooID(ctx context.Context, arg sqlcdb.ClearConflictingYahooIDParams) error
}

// ProcessPlayerBatchResult contains combined download and import statistics.
type ProcessPlayerBatchResult struct {
	shared.FetchStats // Download stats (Downloaded, CacheHits, Missing)

	// Import stats
	Imported       int               // Players imported to database
	Matched        int               // Players matched with Yahoo IDs
	Origins        core.OriginCounts // Tracks where player landings were read from
	AwardsImported int               // Player award rows upserted
	TotalsImported int               // Player season total rows upserted
	// MatchReasons counts the imported landings by Yahoo matching outcome,
	// keyed by matching.MatchReason.String() ("name+jersey",
	// "team-tiebreaker", "ambiguous", "no-match", ...), so two runs' matches
	// can be compared step by step. Players imported without a landing are
	// not matched and not counted.
	MatchReasons map[string]int
	// BirthDatePagesDownloaded counts the Yahoo Sports player pages
	// downloaded for a birth date tie-break, including a downloaded page
	// that then failed to parse or be stored (a stored page is read, not
	// counted); BirthDatePagesFailed the pages that could not be read,
	// downloaded, parsed or stored, each once per batch, whose tied
	// candidates were matched without a birth date.
	BirthDatePagesDownloaded int
	BirthDatePagesFailed     int
	// BirthDatePagesMissing counts the pages not asked for, each once per
	// batch, because their 404 was recorded recently
	// (resource.MissingYahooPlayer).
	BirthDatePagesMissing int
	Errors                []string // Error messages for failed players (ProcessPlayerBatch only)
}

// Stages at which processing one player can fail, as recorded in
// process_players_manifest_errors.stage; a new stage must also be added to
// that column's CHECK constraint (migration 000025).
const (
	StageMissingImport = "missing_import" // importing a player whose landing is missing
	StageRead          = "read"           // reading the stored landing
	StageUpsert        = "upsert"         // upserting the player row
	StageCareer        = "career"         // upserting awards and season totals
)

// PlayerError is one player's failure in a batch: the stage it failed at and
// the message ProcessPlayerBatch has always reported for it.
type PlayerError struct {
	PlayerID int64
	Stage    string
	Message  string
}

// batchOutcome is what processing one batch of players produced so far.
type batchOutcome struct {
	result ProcessPlayerBatchResult
	errors []PlayerError
	// unavailableBirthDates holds the Yahoo IDs whose birth date page failed
	// in this batch, so later landings do not request it again.
	unavailableBirthDates map[store.YahooPlayerID]struct{}
}

// fail records a per-player error; the batch goes on with the next player.
func (o *batchOutcome) fail(playerID int64, stage, message string) {
	o.errors = append(o.errors, PlayerError{PlayerID: playerID, Stage: stage, Message: message})
}

// errorMessages returns the messages of errs, in order.
func errorMessages(errs []PlayerError) []string {
	if len(errs) == 0 {
		return nil
	}
	messages := make([]string, len(errs))
	for i, e := range errs {
		messages[i] = e.Message
	}
	return messages
}

// ProcessPlayerBatch downloads player landing pages (if needed) and imports them to the database.
// This combines DownloadPlayerLandingBatchActivity and ImportPlayerBatchActivity into a single pass.
// ProcessPlayersWorkflow chains started before the player manifest still
// call it; new chains call ProcessPlayerManifestBatch.
func (a *Activities) ProcessPlayerBatch(ctx context.Context, players []store.BoxscorePlayer) (ProcessPlayerBatchResult, error) {
	out, err := a.processPlayerBatch(ctx, players, EnsureYahooIDPoolInput{})
	out.result.Errors = errorMessages(out.errors)
	return out.result, err
}

// processPlayerBatch is the per-player body shared by ProcessPlayerBatch and
// ProcessPlayerManifestBatch. Every step upserts, so a retried or
// overlapping attempt converges on the same rows. When the Yahoo ID pool
// holds fewer than yahooPool.PoolSize entries, Redis lost it (TTL expiry or
// a flush; the hash never shrinks during a run) or another batch is
// rebuilding it: it is rebuilt before matching rather than matching against
// a partial pool. A zero PoolSize (legacy chains) skips the check.
func (a *Activities) processPlayerBatch(ctx context.Context, players []store.BoxscorePlayer, yahooPool EnsureYahooIDPoolInput) (batchOutcome, error) {
	out := batchOutcome{result: ProcessPlayerBatchResult{Origins: core.OriginCounts{}}}
	result := &out.result

	if len(players) == 0 {
		return out, nil
	}

	pool, err := a.loadYahooIDPool(ctx, yahooPool)
	if err != nil {
		return out, err
	}

	names := matching.NewNameIndex(pool)
	var matchedYahooIDs []store.YahooPlayerID

	for _, p := range players {
		downloadStatus, err := a.cachePlayerLanding(ctx, p)
		if err != nil {
			return out, err
		}

		switch downloadStatus {
		case playerLandingDownloaded:
			result.Downloaded++
			result.Origins.Record(core.OriginRemoteNHLAPI)
		case playerLandingMissing:
			result.Missing++
			if err := a.importMissingPlayer(ctx, p); err != nil {
				out.fail(p.ID, StageMissingImport, fmt.Sprintf("player %d (missing): import error: %v", p.ID, err))
			} else {
				result.Imported++
			}
			continue
		case playerLandingCached:
			// File exists in storage — will be read via GobCache below
		}

		yahooID, matched, err := a.importPlayerLanding(ctx, p, downloadStatus, pool, names, &out)
		if err != nil {
			return out, err
		}
		if matched {
			matchedYahooIDs = append(matchedYahooIDs, yahooID)
		}
	}

	if len(matchedYahooIDs) > 0 {
		if err := RemoveFromYahooIDPool(ctx, a.RedisClient, matchedYahooIDs); err != nil {
			log.Warn().Err(err).Int("count", len(matchedYahooIDs)).Msg("Failed to remove matched Yahoo IDs")
		}
	}

	logProcessPlayerBatch(len(players), out)
	return out, nil
}

// loadYahooIDPool loads the Yahoo ID pool, rebuilding it first when it holds
// fewer than the expected.PoolSize entries the chain saved.
func (a *Activities) loadYahooIDPool(ctx context.Context, expected EnsureYahooIDPoolInput) (map[store.YahooPlayerID]*store.YahooPlayer, error) {
	yahooPool, err := LoadYahooIDPool(ctx, a.RedisClient)
	if err != nil {
		return nil, fmt.Errorf("load yahoo pool: %w", err)
	}
	if len(yahooPool) >= expected.PoolSize {
		return yahooPool, nil
	}
	rebuilt, err := a.rebuildYahooIDPool(ctx, EnsureYahooIDPoolResult{}, expected)
	if err != nil {
		return nil, fmt.Errorf("rebuild lost yahoo pool: %w", err)
	}
	log.Warn().Int("expected", expected.PoolSize).Int("found", len(yahooPool)).Int("rebuilt", rebuilt.PoolSize).
		Msg("Yahoo ID pool lost during the batch, rebuilt")
	yahooPool, err = LoadYahooIDPool(ctx, a.RedisClient)
	if err != nil {
		return nil, fmt.Errorf("load rebuilt yahoo pool: %w", err)
	}
	return yahooPool, nil
}

// logProcessPlayerBatch logs the outcome of one batch.
func logProcessPlayerBatch(batchSize int, out batchOutcome) {
	result := out.result
	log.Info().
		Int("batch_size", batchSize).
		Int("downloaded", result.Downloaded).
		Int("cache_hits", result.Origins.Total()-result.Downloaded).
		Int("missing", result.Missing).
		Int("imported", result.Imported).
		Int("matched", result.Matched).
		Int("errors", len(out.errors)).
		Msg("Process player batch complete")
}

// importPlayerLanding reads p's stored landing, matches it to a Yahoo ID from
// yahooPool (indexed by names, so its name candidates are computed once for
// the birth dates and the match) and upserts the player with its career data, recording the
// outcome in out. It returns the matched Yahoo ID, if any, so the caller
// can remove it from the pool once the batch is done, and an error only
// when ctx is done while the Yahoo birth dates are fetched.
func (a *Activities) importPlayerLanding(
	ctx context.Context,
	p store.BoxscorePlayer,
	downloadStatus playerLandingStatus,
	yahooPool map[store.YahooPlayerID]*store.YahooPlayer,
	names *matching.NameIndex,
	out *batchOutcome,
) (store.YahooPlayerID, bool, error) {
	result := &out.result
	landingRes := resource.PlayerLanding{PlayerID: nhl.PlayerID(p.ID)}
	landing, origin, err := a.GobCache.ReadParsedCached(ctx, a.Storage, landingRes)
	if err != nil {
		out.fail(p.ID, StageRead, fmt.Sprintf("player %d: read error: %v", p.ID, err))
		return 0, false, nil
	}
	if downloadStatus == playerLandingCached {
		result.Origins.Record(origin)
	}

	candidates := names.Candidates(landing)
	if err := a.addYahooBirthDates(ctx, landing, landingBirthDate(landing), candidates, yahooPool, out); err != nil {
		return 0, false, err
	}
	matchResult := matchLandingYahooID(landing, candidates, a.namesakeSeasons(ctx, landing))
	if err := a.upsertLandingPlayer(ctx, p.ID, landing, matchResult); err != nil {
		errMsg := fmt.Sprintf("player %d (%s %s): upsert error: %v",
			p.ID, landing.FirstName.Default, landing.LastName.Default, err)
		if matchResult.Matched {
			errMsg = fmt.Sprintf("player %d (%s %s, yahoo_id=%d): upsert error: %v",
				p.ID, landing.FirstName.Default, landing.LastName.Default, matchResult.YahooID, err)
		}
		out.fail(p.ID, StageUpsert, errMsg)
		return 0, false, nil
	}

	result.Imported++
	if matchResult.Matched {
		result.Matched++
	}
	result.countMatchReason(matchResult.Reason)

	awards, totals, err := a.upsertPlayerCareerData(ctx, landing)
	if err != nil {
		out.fail(p.ID, StageCareer, fmt.Sprintf("player %d career data: %v", p.ID, err))
	} else {
		result.AwardsImported += awards
		result.TotalsImported += totals
	}
	return matchResult.YahooID, matchResult.Matched, nil
}

// countMatchReason counts one imported landing's matching outcome.
func (r *ProcessPlayerBatchResult) countMatchReason(reason matching.MatchReason) {
	if r.MatchReasons == nil {
		r.MatchReasons = make(map[string]int)
	}
	r.MatchReasons[reason.String()]++
}

// upsertLandingPlayer upserts the player of landing with its Yahoo match.
// A matched Yahoo ID is first cleared from every player but nhlID; a failure
// there is logged, and the upsert reports any remaining conflict.
func (a *Activities) upsertLandingPlayer(
	ctx context.Context,
	nhlID int64,
	landing *nhl.PlayerLanding,
	matchResult matching.YahooIDMatchResult,
) error {
	if matchResult.Matched {
		clearParams := sqlcdb.ClearConflictingYahooIDParams{
			YahooID: pgtype.Int8{Int64: int64(matchResult.YahooID), Valid: true},
			ID:      nhlID,
		}
		if err := a.Queries.ClearConflictingYahooID(ctx, clearParams); err != nil {
			log.Warn().Err(err).
				Int64("nhl_id", nhlID).
				Int("yahoo_id", int(matchResult.YahooID)).
				Msg("Failed to clear conflicting yahoo_id")
		}
	}
	return a.Queries.UpsertPlayer(ctx, buildProcessUpsertParams(landing, matchResult))
}

// matchLandingYahooID matches a landing to a Yahoo ID among its name
// candidates by jersey, birth date, seasons (when namesakes is not nil) and
// current team. A matching warning is logged, not returned.
func matchLandingYahooID(
	landing *nhl.PlayerLanding,
	candidates matching.Candidates,
	namesakes matching.NamesakeSeasons,
) matching.YahooIDMatchResult {
	var teamAbbrev string
	if landing.CurrentTeamAbbrev != nil {
		teamAbbrev = *landing.CurrentTeamAbbrev
	}
	matchResult, err := candidates.Match(landing, teamAbbrev, landingBirthDate(landing), namesakes)
	if err != nil {
		log.Debug().
			Err(err).
			Int64("nhl_id", landing.PlayerID.Int64()).
			Str("name", landing.FirstName.Default+" "+landing.LastName.Default).
			Msg("Yahoo ID matching warning")
	}
	return matchResult
}

// landingBirthDate is landing's birth date, zero when it has none.
func landingBirthDate(landing *nhl.PlayerLanding) time.Time {
	if landing.BirthDate == "" {
		return time.Time{}
	}
	return shared.ParseDate(landing.BirthDate)
}

// upsertPlayerCareerData upserts awards and season totals for a single player.
// Returns the number of awards and season totals upserted.
func (a *Activities) upsertPlayerCareerData(ctx context.Context, landing *nhl.PlayerLanding) (int, int, error) {
	playerID := landing.PlayerID.Int64()

	var awardParams []sqlcdb.UpsertPlayerAwardBatchParams
	for _, award := range landing.Awards {
		trophyName := award.Trophy.Default
		for _, awardSeason := range award.Seasons {
			awardParams = append(awardParams, sqlcdb.UpsertPlayerAwardBatchParams{
				PlayerID:   playerID,
				TrophyName: trophyName,
				Season:     int32(awardSeason.SeasonID.StartYear()),
			})
		}
	}
	if len(awardParams) > 0 {
		if err := shared.ExecBatch(a.CareerQueries.UpsertPlayerAwardBatch(ctx, awardParams), func(i int) string {
			return fmt.Sprintf("award trophy %q season %d", awardParams[i].TrophyName, awardParams[i].Season)
		}); err != nil {
			return 0, 0, err
		}
	}

	var totalParams []sqlcdb.UpsertPlayerSeasonTotalBatchParams
	intlSeen := make(map[string]sqlcdb.UpsertInternationalSeasonTeamParams)
	for _, st := range landing.SeasonTotals {
		var sequence int32
		if st.Sequence != nil {
			sequence = int32(*st.Sequence)
		}
		// Only honor a team_id when it's meaningful for the FK on
		// player_season_totals.season_team_id_fkey: NHL rows match NHL
		// franchises in season_teams, international rows match the
		// 60-67 IDs we upsert ourselves. For other leagues (PCHA, WHA,
		// AHL, juniors, ...) the lookup may incidentally match an NHL
		// team_id (e.g., "Victoria Cougars" in PCHA = the 1926-27 NHL
		// franchise) — leave team_id NULL there so the FK skips.
		var teamID pgtype.Int8
		if tid, err := matching.LookupTeamIDByName(st.TeamName.Default); err == nil {
			isInt := matching.IsInternationalTeam(tid)
			if st.LeagueAbbrev == "NHL" || isInt {
				teamID = pgtype.Int8{Int64: tid, Valid: true}
			}
			if isInt {
				if info, err := matching.LookupTeamByID(tid); err == nil {
					key := fmt.Sprintf("%d:%d", st.Season.ID(), tid)
					intlSeen[key] = sqlcdb.UpsertInternationalSeasonTeamParams{
						Season:   int32(st.Season.ID()),
						TeamID:   tid,
						FullName: info.FullName,
						Abbrev:   info.Abbrev,
					}
				}
			}
		}
		totalParams = append(totalParams, sqlcdb.UpsertPlayerSeasonTotalBatchParams{
			PlayerID:     playerID,
			Season:       int32(st.Season.ID()),
			GameType:     sqlcdb.GameType(st.GameType.Label()),
			LeagueAbbrev: st.LeagueAbbrev,
			TeamName:     st.TeamName.Default,
			TeamID:       teamID,
			Sequence:     sequence,
			GamesPlayed:  int32(st.GamesPlayed),
			Goals:        pgconv.PtrToInt4(st.Goals),
			Assists:      pgconv.PtrToInt4(st.Assists),
			Points:       pgconv.PtrToInt4(st.Points),
			PlusMinus:    pgconv.PtrToInt4(st.PlusMinus),
			PIM:          pgconv.PtrToInt4(st.PIM),
		})
	}
	// Ensure season_teams rows exist for any international (season, team_id)
	// pairs this player references, so the FK on player_season_totals does
	// not roll back the batch.
	for _, p := range intlSeen {
		if err := a.CareerQueries.UpsertInternationalSeasonTeam(ctx, p); err != nil {
			return len(awardParams), 0, fmt.Errorf("upsert international season-team season=%d team_id=%d: %w",
				p.Season, p.TeamID, err)
		}
	}
	if len(totalParams) > 0 {
		if err := shared.ExecBatch(a.CareerQueries.UpsertPlayerSeasonTotalBatch(ctx, totalParams), func(i int) string {
			return fmt.Sprintf("season total season %d league %s", totalParams[i].Season, totalParams[i].LeagueAbbrev)
		}); err != nil {
			return len(awardParams), 0, err
		}
	}

	return len(awardParams), len(totalParams), nil
}

// buildProcessUpsertParams creates UpsertPlayerParams from PlayerLanding and match result.
func buildProcessUpsertParams(landing *nhl.PlayerLanding, match matching.YahooIDMatchResult) sqlcdb.UpsertPlayerParams {
	firstName := strings.TrimSpace(landing.FirstName.Default)
	lastName := strings.TrimSpace(landing.LastName.Default)

	params := sqlcdb.UpsertPlayerParams{
		ID:                  landing.PlayerID.Int64(),
		FirstName:           firstName,
		LastName:            lastName,
		FirstNameNormalized: matching.NormalizeName(firstName),
		LastNameNormalized:  matching.NormalizeName(lastName),
		Position:            stringToNullPlayerPosition(string(landing.Position)),
		ShootsCatches:       stringToNullHandSide(string(landing.ShootsCatches)),
		HeightInches:        pgtype.Int4{Int32: int32(landing.HeightInInches), Valid: landing.HeightInInches > 0},
		WeightPounds:        pgtype.Int4{Int32: int32(landing.WeightInPounds), Valid: landing.WeightInPounds > 0},
		IsActive:            landing.IsActive,
		HeadshotURL:         strings.TrimSpace(landing.Headshot),
	}

	if match.Matched {
		params.YahooID = pgtype.Int8{Int64: int64(match.YahooID), Valid: true}
		params.YahooHomeURL = fmt.Sprintf("%s%d/", yahooPlayerBaseURL, match.YahooID)
		params.YahooImage = match.ImageURL
	}

	params.TeamID = pgconv.PtrToInt8(landing.CurrentTeamID)

	if landing.SweaterNumber != nil && *landing.SweaterNumber > 0 {
		params.SweaterNumber = pgconv.PtrToInt4(landing.SweaterNumber)
	}

	params.BirthDate = shared.ParseDateToPgDate(landing.BirthDate)

	if landing.BirthCity != nil {
		params.BirthCity = pgtype.Text{String: strings.TrimSpace(landing.BirthCity.Default), Valid: true}
	}
	if landing.BirthStateProvince != nil {
		params.BirthStateProvince = pgtype.Text{String: strings.TrimSpace(landing.BirthStateProvince.Default), Valid: true}
	}
	params.BirthCountry = pgconv.PtrToTextTrimmed(landing.BirthCountry)
	params.HeroImageURL = pgconv.PtrToTextTrimmed(landing.HeroImage)
	params.PlayerSlug = pgconv.PtrToTextTrimmed(landing.PlayerSlug)

	if landing.DraftDetails != nil {
		params.DraftYear = pgtype.Int4{Int32: int32(landing.DraftDetails.Year), Valid: true}
		params.DraftTeamAbbrev = pgtype.Text{String: strings.TrimSpace(landing.DraftDetails.TeamAbbrev), Valid: true}
		params.DraftRound = pgtype.Int4{Int32: int32(landing.DraftDetails.Round), Valid: true}
		params.DraftPickInRound = pgtype.Int4{Int32: int32(landing.DraftDetails.PickInRound), Valid: true}
		params.DraftOverallPick = pgtype.Int4{Int32: int32(landing.DraftDetails.OverallPick), Valid: true}
	}

	return params
}

// importMissingPlayer imports a player with minimal info from boxscore data.
// These are players who returned 404 from the NHL API but appear in boxscores.
func (a *Activities) importMissingPlayer(ctx context.Context, p store.BoxscorePlayer) error {
	firstName := strings.TrimSpace(p.FirstName)
	lastName := strings.TrimSpace(p.LastName)
	position := strings.TrimSpace(p.Position)

	params := sqlcdb.UpsertPlayerParams{
		ID:                  p.ID,
		FirstName:           firstName,
		LastName:            lastName,
		FirstNameNormalized: matching.NormalizeName(firstName),
		LastNameNormalized:  matching.NormalizeName(lastName),
		Position:            stringToNullPlayerPosition(position),
		IsActive:            false,
	}

	log.Debug().
		Int64("player_id", p.ID).
		Str("name", firstName+" "+lastName).
		Str("position", position).
		Msg("Importing missing player with minimal info")

	return a.Queries.UpsertPlayer(ctx, params)
}

// stringToNullPlayerPosition converts a string to NullPlayerPosition, returning invalid for empty strings.
func stringToNullPlayerPosition(s string) sqlcdb.NullPlayerPosition {
	s = strings.TrimSpace(s)
	if s == "" {
		return sqlcdb.NullPlayerPosition{}
	}
	return sqlcdb.NullPlayerPosition{PlayerPosition: sqlcdb.PlayerPosition(s), Valid: true}
}

// stringToNullHandSide converts a string to NullHandSide, returning invalid for empty strings.
func stringToNullHandSide(s string) sqlcdb.NullHandSide {
	s = strings.TrimSpace(s)
	if s == "" {
		return sqlcdb.NullHandSide{}
	}
	return sqlcdb.NullHandSide{HandSide: sqlcdb.HandSide(s), Valid: true}
}
