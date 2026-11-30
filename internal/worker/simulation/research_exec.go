package simulation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// researchQueries is what the research tools read (sim_research.sql). Every
// query reading games or standings takes the turn's sim date as its
// horizon; only the team abbreviations and the player lookups by ID
// (playerLookupQueries) read no games.
type researchQueries interface {
	CountSimResearchPlayerNameMatches(ctx context.Context, arg sqlcdb.CountSimResearchPlayerNameMatchesParams) (int32, error)
	SearchSimResearchPlayers(ctx context.Context, arg sqlcdb.SearchSimResearchPlayersParams) ([]sqlcdb.SearchSimResearchPlayersRow, error)
	ListSimResearchSkaterGameLog(ctx context.Context, arg sqlcdb.ListSimResearchSkaterGameLogParams) ([]sqlcdb.ListSimResearchSkaterGameLogRow, error)
	ListSimResearchGoalieGameLog(ctx context.Context, arg sqlcdb.ListSimResearchGoalieGameLogParams) ([]sqlcdb.ListSimResearchGoalieGameLogRow, error)
	ListSimResearchSkaterTotals(ctx context.Context, arg sqlcdb.ListSimResearchSkaterTotalsParams) ([]sqlcdb.ListSimResearchSkaterTotalsRow, error)
	ListSimResearchGoalieTotals(ctx context.Context, arg sqlcdb.ListSimResearchGoalieTotalsParams) ([]sqlcdb.ListSimResearchGoalieTotalsRow, error)
	ListSimResearchSkaterSeasons(ctx context.Context, arg sqlcdb.ListSimResearchSkaterSeasonsParams) ([]sqlcdb.ListSimResearchSkaterSeasonsRow, error)
	ListSimResearchGoalieSeasons(ctx context.Context, arg sqlcdb.ListSimResearchGoalieSeasonsParams) ([]sqlcdb.ListSimResearchGoalieSeasonsRow, error)
	ListSimResearchTeamPastGames(ctx context.Context, arg sqlcdb.ListSimResearchTeamPastGamesParams) ([]sqlcdb.ListSimResearchTeamPastGamesRow, error)
	ListSimResearchTeamUpcomingGames(ctx context.Context, arg sqlcdb.ListSimResearchTeamUpcomingGamesParams) ([]sqlcdb.ListSimResearchTeamUpcomingGamesRow, error)
	ListSimResearchStandings(ctx context.Context, arg sqlcdb.ListSimResearchStandingsParams) ([]sqlcdb.ListSimResearchStandingsRow, error)
	ListSimResearchTeamAbbrevs(ctx context.Context, season int32) ([]sqlcdb.ListSimResearchTeamAbbrevsRow, error)
	playerLookupQueries
}

// Availability labels of a player in research results, from the agent's
// point of view.
const (
	availabilityYours        = "yours"
	availabilityFreeAgent    = "free_agent"
	availabilityOnWaivers    = "on_waivers"
	availabilityPendingClaim = "your_pending_claim"
	availabilityAvailable    = "available"
	availabilityUnavailable  = "unavailable"
)

// researcher answers research calls for one turn. Its horizon is the
// turn's sim date, never an argument: every game it reads is before asOf.
type researcher struct {
	q      researchQueries
	season int32
	asOf   pgtype.Date
	// freeAgents lists the players the agent may add_player right now
	// (nil in the draft, which does not offer free_agents).
	freeAgents func() []int64
	// availability labels a player for the agent (one of the
	// availability* constants).
	availability func(playerID int64) string
}

// researchArgError is a research call rejected for its arguments; the
// model gets the message back and may retry.
type researchArgError struct{ msg string }

func (e researchArgError) Error() string { return e.msg }

func argErrorf(format string, args ...any) error {
	return researchArgError{msg: fmt.Sprintf(format, args...)}
}

// isResearchArgError reports whether err rejects the call's arguments
// (rather than failing a query).
func isResearchArgError(err error) bool {
	var argErr researchArgError
	return errors.As(err, &argErr)
}

// run answers one research call with its JSON result.
func (r researcher) run(ctx context.Context, act researchAction) (string, error) {
	switch a := act.(type) {
	case SearchPlayerArgs:
		return r.searchPlayer(ctx, a)
	case PlayerGameLogArgs:
		return r.playerGameLog(ctx, a)
	case PlayerStatsToDateArgs:
		return r.playerStatsToDate(ctx, a)
	case TeamScheduleArgs:
		return r.teamSchedule(ctx, a)
	case StandingsAsOfArgs:
		return r.standingsAsOf(ctx)
	case FreeAgentsArgs:
		if r.freeAgents == nil {
			return "", argErrorf("free_agents is not available in this phase")
		}
		return r.listFreeAgents(ctx, a)
	case PriorSeasonStatsArgs:
		return r.priorSeasonStats(ctx, a)
	default:
		return "", fmt.Errorf("simulation: research tool %q has no handler", act.ToolName())
	}
}

// boundedInt returns an optional integer argument, def when absent,
// rejecting a value outside [lo, hi] before it is narrowed.
func boundedInt(name string, v *int64, def, lo, hi int64) (int32, error) {
	if v == nil {
		return int32(def), nil
	}
	if *v < lo || *v > hi {
		return 0, argErrorf("%s must be between %d and %d (got %d)", name, lo, hi, *v)
	}
	return int32(*v), nil
}

// requirePlayerID rejects a non-positive player ID.
func requirePlayerID(name string, id int64) error {
	if id <= 0 {
		return argErrorf("%s must be a positive NHL player ID (got %d)", name, id)
	}
	return nil
}

// asOfLabel is the as_of value of every result: the first day not visible.
func (r researcher) asOfLabel() string {
	return "games before " + pgconv.FormatDate(r.asOf)
}

// recentFrom is the first day of a recentDays-long window ending the day
// before the sim date.
func (r researcher) recentFrom(recentDays int32) pgtype.Date {
	return pgtype.Date{Time: r.asOf.Time.AddDate(0, 0, -int(recentDays)), Valid: true}
}

// lookupPlayer loads one player, rejecting an unknown ID.
func (r researcher) lookupPlayer(ctx context.Context, id int64) (sqlcdb.Player, error) {
	players, err := loadPlayersByIDs(ctx, r.q, []int64{id})
	if err != nil {
		return sqlcdb.Player{}, fmt.Errorf("simulation: research player lookup: %w", err)
	}
	p, ok := players[id]
	if !ok {
		return sqlcdb.Player{}, argErrorf("unknown player_id %d", id)
	}
	return p, nil
}

// teamAbbrevs maps the season's team IDs to their abbreviations.
func (r researcher) teamAbbrevs(ctx context.Context) (map[int64]string, error) {
	rows, err := r.q.ListSimResearchTeamAbbrevs(ctx, r.season)
	if err != nil {
		return nil, fmt.Errorf("simulation: research team abbreviations: %w", err)
	}
	out := make(map[int64]string, len(rows))
	for _, row := range rows {
		out[row.TeamID] = row.Abbrev
	}
	return out, nil
}

// label returns a player's availability, empty without a labeller.
func (r researcher) label(id int64) string {
	if r.availability == nil {
		return ""
	}
	return r.availability(id)
}

// capRows encodes build(rows[:n], omitted) for the largest n whose JSON
// fits MaxResearchResultBytes, dropping rows from the end. With no row
// left the header alone is returned, whatever its size (every header is a
// few short fields).
func capRows[T any](rows []T, build func(kept []T, omitted int) any) (string, error) {
	for n := len(rows); ; n-- {
		encoded, err := json.Marshal(build(rows[:n], len(rows)-n))
		if err != nil {
			return "", fmt.Errorf("simulation: encode research result: %w", err)
		}
		if len(encoded) <= MaxResearchResultBytes || n == 0 {
			return string(encoded), nil
		}
	}
}

// sortedIDs returns the keys of set in ascending order.
func sortedIDs(set map[int64]struct{}) []int64 {
	out := make([]int64, 0, len(set))
	for id := range set {
		out = append(out, id)
	}
	slices.Sort(out)
	return out
}

// toiPerGame formats total seconds over games as m:ss per game.
func toiPerGame(totalSeconds int64, games int32) string {
	if games <= 0 {
		return "0:00"
	}
	perGame := time.Duration(totalSeconds/int64(games)) * time.Second
	return fmt.Sprintf("%d:%02d", int(perGame.Minutes()), int(perGame.Seconds())%secondsPerMinute)
}

const secondsPerMinute = 60
