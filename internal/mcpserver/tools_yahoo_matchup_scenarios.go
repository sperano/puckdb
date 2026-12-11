package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/rs/zerolog/log"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

const (
	matchupScenariosToolName = "get_yahoo_matchup_scenarios"
	scenariosArg             = "scenarios"
	// defaultScenarioDraws keeps a run to a few seconds while a 2-point
	// change stays beyond the noise of most moves.
	defaultScenarioDraws = 2000
	// maxScenarioDraws bounds one call's forecast.
	maxScenarioDraws = 10_000
	// minScenarioDraws keeps the standard errors meaningful.
	minScenarioDraws = 100
	// defaultScenarioSeed makes two calls without a seed comparable.
	defaultScenarioSeed = 1
	// maxScenarioOutputBytes bounds the result: the baseline and
	// matchupodds.MaxScenarios scenarios stay far below it.
	maxScenarioOutputBytes = 96 * 1024
	// maxScenarioPickups bounds a scenario's pickups (the moves together
	// are matchupodds.MaxScenarioMoves).
	maxScenarioPickups = matchupodds.MaxScenarioMoves
)

// Arguments of the matchup scenarios tool and of its scenario objects.
var (
	scenarioDrawsParam = intArg{name: "draws", min: minScenarioDraws, max: maxScenarioDraws}
	scenarioSeedParam  = intArg{name: "seed", min: 0, max: maxExactJSONInteger}
	scenarioPlayerArg  = intArg{name: "player_id", min: minimumPositiveInteger, max: math.MaxInt32}
)

// MatchupScenarioRunner compares a team's matchup scenarios;
// *matchupodds.Limited satisfies it.
type MatchupScenarioRunner interface {
	Scenarios(ctx context.Context, req matchupodds.ScenarioRequest) (matchupodds.ScenarioReport, error)
}

// matchupScenarioClock is the comparison's current time; a variable so
// tests pin it.
var matchupScenarioClock = time.Now

func yahooMatchupScenariosTool(q yahooQueries, guard leagueGuard, runner MatchupScenarioRunner) server.ServerTool {
	return server.ServerTool{
		Tool: mcp.NewTool(matchupScenariosToolName,
			mcp.WithDescription("Odds of one Yahoo team's current head-to-head category matchup (the imported matchup covering "+
				"today) and how roster moves for the rest of the week change them: pickups (add an unrostered player, optionally "+
				"dropping one), benchings and forced starts (a goalie start, say). The week is simulated once from the season's "+
				"forecast and every scenario plays the same draws, so each change is paired: per category and for the matchup, "+
				"win/tie/loss before and after, the change in percentage points with its Monte Carlo standard error, and a "+
				"verdict (better, worse, no_clear_change: within simulation noise or under 1 point). The same arguments and "+
				"seed give the same numbers. Recommendations only: nothing is submitted to Yahoo. Read '## Interpretation' and "+
				"'## Warnings' before advising; a scenario that breaks a rule (a player not in the pool, a drop not on the "+
				"roster, no add left) is listed with its problems and not simulated."),
			mcp.WithNumber(leagueIDArg, mcp.Required(), mcp.Description("Yahoo league ID (use get_yahoo_leagues to find IDs)")),
			mcp.WithNumber(yahooTeamIDParam.name, mcp.Required(), mcp.Description("Yahoo team ID whose matchup is simulated")),
			mcp.WithArray(scenariosArg, mcp.MaxItems(matchupodds.MaxScenarios), mcp.Items(scenarioSchema()),
				mcp.Description(fmt.Sprintf("Scenarios to compare with the baseline, at most %d; omit for the baseline alone",
					matchupodds.MaxScenarios))),
			mcp.WithNumber(scenarioDrawsParam.name, mcp.Description(fmt.Sprintf("Simulated draws, %d to %d (default %d); more draws shrink the standard errors",
				minScenarioDraws, maxScenarioDraws, defaultScenarioDraws)),
				mcp.Min(minScenarioDraws), mcp.Max(maxScenarioDraws), mcp.MultipleOf(minimumPositiveInteger)),
			mcp.WithNumber(scenarioSeedParam.name, mcp.Description(fmt.Sprintf("Random seed (default %d)", defaultScenarioSeed)),
				mcp.Min(0), mcp.MultipleOf(minimumPositiveInteger)),
		),
		Handler: guard.scoped(func(ctx context.Context, req mcp.CallToolRequest, leagueID int32) (*mcp.CallToolResult, error) {
			return matchupScenariosResult(ctx, q, runner, req, leagueID)
		}),
	}
}

// scenarioSchema is the JSON schema of one scenario object.
func scenarioSchema() map[string]any {
	ids := map[string]any{"type": "integer", "minimum": minimumPositiveInteger}
	dates := map[string]any{"type": "array", "minItems": 1, "maxItems": planner.MaxWindowDays,
		"items":       map[string]any{"type": "string", "format": "date"},
		"description": "Days (YYYY-MM-DD) left in the week; omit for every day left"}
	lineup := func(description string) map[string]any {
		return map[string]any{"type": "array", "maxItems": matchupodds.MaxScenarioMoves, "description": description,
			"items": map[string]any{"type": "object", "required": []string{"player_id"}, "additionalProperties": false,
				"properties": map[string]any{"player_id": ids, "dates": dates}}}
	}
	return map[string]any{
		"type": "object", "additionalProperties": false,
		"properties": map[string]any{
			"name": map[string]any{"type": "string", "maxLength": matchupodds.MaxScenarioNameRunes},
			"pickups": map[string]any{"type": "array", "maxItems": maxScenarioPickups,
				"description": "Unrostered players to add (Yahoo IDs); from = first day he can start (default: the day a waiver claim made now processes)",
				"items": map[string]any{"type": "object", "required": []string{"add_player_id"}, "additionalProperties": false,
					"properties": map[string]any{"add_player_id": ids, "drop_player_id": ids,
						"from": map[string]any{"type": "string", "format": "date"}}}},
			"bench": lineup("Players of the team kept out of the lineup (Yahoo IDs)"),
			"start": lineup("Players of the team put in the lineup ahead of everyone (Yahoo IDs), e.g. a goalie start"),
		},
		"description": fmt.Sprintf("One scenario: pickups, bench and start together hold 1 to %d moves", matchupodds.MaxScenarioMoves),
	}
}

func matchupScenariosResult(ctx context.Context, q yahooQueries, runner MatchupScenarioRunner, req mcp.CallToolRequest,
	leagueID int32) (*mcp.CallToolResult, error) {
	league, err := loadLeague(ctx, q, leagueID)
	if errors.Is(err, errLeagueNotImported) {
		return unknownLeagueResult(leagueID), nil
	}
	if err != nil {
		return scenarioErrorResult(err, leagueID), nil
	}
	request, errResult := matchupScenarioRequestOf(req, league)
	if errResult != nil {
		return errResult, nil
	}
	_, err = q.GetYahooTeam(ctx, sqlcdb.GetYahooTeamParams{LeagueID: leagueID, ID: int32(request.TeamID)})
	if errors.Is(err, pgx.ErrNoRows) {
		return mcp.NewToolResultError(fmt.Sprintf("team %d not found in league %d (use get_yahoo_teams_by_league)", request.TeamID, leagueID)), nil
	}
	if err != nil {
		return nil, fmt.Errorf("load team %d of league %d: %w", request.TeamID, leagueID, err)
	}
	report, err := runner.Scenarios(ctx, request)
	if err != nil {
		return scenarioErrorResult(err, leagueID), nil
	}
	var b strings.Builder
	if err := matchupodds.RenderScenariosMarkdown(&b, report); err != nil {
		return nil, err
	}
	if b.Len() > maxScenarioOutputBytes {
		return mcp.NewToolResultError(fmt.Sprintf("matchup scenarios result is %d bytes; maximum is %d: compare fewer scenarios",
			b.Len(), maxScenarioOutputBytes)), nil
	}
	return mcp.NewToolResultText(b.String()), nil
}

// scenarioCallerErrors are the errors whose text is meant for the caller:
// the request, the league's format or rules, its matchup, rosters or
// projection are unusable, or the call was cancelled.
var scenarioCallerErrors = []error{
	matchupodds.ErrInvalidRequest, matchupodds.ErrUnsupportedFormat, matchupodds.ErrNoMatchup, matchupodds.ErrWeekOver,
	planner.ErrUnsupportedLeague, planner.ErrNoRoster, draft.ErrNoRules,
	context.Canceled, context.DeadlineExceeded,
}

// scenarioInternalErrorText answers any other error, whose text (a database
// error, say) stays in the server's log.
const scenarioInternalErrorText = "the matchup scenarios failed on the server; try again later"

func scenarioErrorResult(err error, leagueID int32) *mcp.CallToolResult {
	for _, callerErr := range scenarioCallerErrors {
		if errors.Is(err, callerErr) {
			return mcp.NewToolResultError(err.Error())
		}
	}
	log.Error().Err(err).Str("tool", matchupScenariosToolName).Int32("league_id", leagueID).Msg("matchup scenarios failed")
	return mcp.NewToolResultError(scenarioInternalErrorText)
}

// matchupScenarioRequestOf reads the arguments besides league_id.
func matchupScenarioRequestOf(req mcp.CallToolRequest, league sqlcdb.YahooLeague) (matchupodds.ScenarioRequest, *mcp.CallToolResult) {
	request := matchupodds.ScenarioRequest{Request: matchupodds.Request{
		Season: int(league.Season), LeagueID: int(league.ID), Now: matchupScenarioClock(),
		Draws: defaultScenarioDraws, Seed: defaultScenarioSeed,
	}}
	teamID, errResult := requireInt[int32](req, yahooTeamIDParam)
	if errResult != nil {
		return request, errResult
	}
	request.TeamID = int(teamID)
	draws, given, errResult := optionalInt[int32](req, scenarioDrawsParam)
	if errResult != nil {
		return request, errResult
	}
	if given {
		request.Draws = int(draws)
	}
	seed, given, errResult := optionalInt[int64](req, scenarioSeedParam)
	if errResult != nil {
		return request, errResult
	}
	if given {
		request.Seed = uint64(seed)
	}
	request.Scenarios, errResult = scenariosOf(req)
	return request, errResult
}

// scenariosOf reads the scenarios argument; absent is none.
func scenariosOf(req mcp.CallToolRequest) ([]matchupodds.Scenario, *mcp.CallToolResult) {
	raw, present := argument(req, scenariosArg)
	if !present {
		return nil, nil
	}
	items, isArray := raw.([]any)
	if !isArray {
		return nil, mcp.NewToolResultError(fmt.Sprintf("invalid %s %s: want an array of objects", scenariosArg, formatRaw(raw)))
	}
	if len(items) > matchupodds.MaxScenarios {
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s lists %d scenarios; at most %d", scenariosArg, len(items), matchupodds.MaxScenarios))
	}
	scenarios := make([]matchupodds.Scenario, 0, len(items))
	for i, item := range items {
		scenario, errResult := scenarioOf(fmt.Sprintf("%s[%d]", scenariosArg, i), item)
		if errResult != nil {
			return nil, errResult
		}
		scenarios = append(scenarios, scenario)
	}
	return scenarios, nil
}

func scenarioOf(path string, raw any) (matchupodds.Scenario, *mcp.CallToolResult) {
	fields, errResult := objectOf(path, raw, "name", "pickups", "bench", "start")
	if errResult != nil {
		return matchupodds.Scenario{}, errResult
	}
	var scenario matchupodds.Scenario
	if name, ok := fields["name"]; ok {
		text, isString := name.(string)
		if !isString || utf8.RuneCountInString(text) > matchupodds.MaxScenarioNameRunes {
			return scenario, mcp.NewToolResultError(fmt.Sprintf("invalid %s.name %s: want a string of at most %d characters",
				path, formatRaw(name), matchupodds.MaxScenarioNameRunes))
		}
		scenario.Name = text
	}
	if scenario.Pickups, errResult = listOf(path+".pickups", fields["pickups"], pickupOf); errResult != nil {
		return scenario, errResult
	}
	if scenario.Bench, errResult = listOf(path+".bench", fields["bench"], lineupChangeOf); errResult != nil {
		return scenario, errResult
	}
	scenario.Start, errResult = listOf(path+".start", fields["start"], lineupChangeOf)
	return scenario, errResult
}

// objectOf reads a JSON object whose keys are all allowed; a null field
// counts as absent.
func objectOf(path string, raw any, allowed ...string) (map[string]any, *mcp.CallToolResult) {
	object, isObject := raw.(map[string]any)
	if !isObject {
		return nil, mcp.NewToolResultError(fmt.Sprintf("invalid %s %s: want an object", path, formatRaw(raw)))
	}
	fields := make(map[string]any, len(object))
	for key, value := range object {
		if !slices.Contains(allowed, key) {
			return nil, mcp.NewToolResultError(fmt.Sprintf("%s has unknown field %s (allowed: %s)", path, formatRaw(key), strings.Join(allowed, ", ")))
		}
		if value != nil {
			fields[key] = value
		}
	}
	return fields, nil
}

// listOf reads an optional array (nil is none) of at most
// matchupodds.MaxScenarioMoves items with item.
func listOf[T any](path string, raw any, item func(string, any) (T, *mcp.CallToolResult)) ([]T, *mcp.CallToolResult) {
	if raw == nil {
		return nil, nil
	}
	items, isArray := raw.([]any)
	if !isArray {
		return nil, mcp.NewToolResultError(fmt.Sprintf("invalid %s %s: want an array", path, formatRaw(raw)))
	}
	if len(items) > matchupodds.MaxScenarioMoves {
		return nil, mcp.NewToolResultError(fmt.Sprintf("%s lists %d items; at most %d", path, len(items), matchupodds.MaxScenarioMoves))
	}
	out := make([]T, 0, len(items))
	for i, raw := range items {
		value, errResult := item(fmt.Sprintf("%s[%d]", path, i), raw)
		if errResult != nil {
			return nil, errResult
		}
		out = append(out, value)
	}
	return out, nil
}

func pickupOf(path string, raw any) (matchupodds.Pickup, *mcp.CallToolResult) {
	fields, errResult := objectOf(path, raw, "add_player_id", "drop_player_id", "from")
	if errResult != nil {
		return matchupodds.Pickup{}, errResult
	}
	var pickup matchupodds.Pickup
	add, present := fields["add_player_id"]
	if !present {
		return pickup, mcp.NewToolResultError(path + ".add_player_id is required")
	}
	id, errResult := convertInteger[int32](intArg{name: path + ".add_player_id", min: scenarioPlayerArg.min, max: scenarioPlayerArg.max}, add)
	if errResult != nil {
		return pickup, errResult
	}
	pickup.AddYahooPlayerID = int(id)
	if drop, ok := fields["drop_player_id"]; ok {
		id, errResult := convertInteger[int32](intArg{name: path + ".drop_player_id", min: scenarioPlayerArg.min, max: scenarioPlayerArg.max}, drop)
		if errResult != nil {
			return pickup, errResult
		}
		pickup.DropYahooPlayerID = int(id)
	}
	if from, ok := fields["from"]; ok {
		day, errResult := parseDate(path+".from", from)
		if errResult != nil {
			return pickup, errResult
		}
		pickup.From = day.Time
	}
	return pickup, nil
}

func lineupChangeOf(path string, raw any) (matchupodds.LineupChange, *mcp.CallToolResult) {
	fields, errResult := objectOf(path, raw, "player_id", "dates")
	if errResult != nil {
		return matchupodds.LineupChange{}, errResult
	}
	var change matchupodds.LineupChange
	player, present := fields["player_id"]
	if !present {
		return change, mcp.NewToolResultError(path + ".player_id is required")
	}
	id, errResult := convertInteger[int32](intArg{name: path + ".player_id", min: scenarioPlayerArg.min, max: scenarioPlayerArg.max}, player)
	if errResult != nil {
		return change, errResult
	}
	change.YahooPlayerID = int(id)
	dates, ok := fields["dates"]
	if !ok {
		return change, nil
	}
	items, isArray := dates.([]any)
	if !isArray {
		return change, mcp.NewToolResultError(fmt.Sprintf("invalid %s.dates %s: want an array of dates", path, formatRaw(dates)))
	}
	if len(items) == 0 {
		return change, mcp.NewToolResultError(fmt.Sprintf("%s.dates is empty; omit it for every day left", path))
	}
	if len(items) > planner.MaxWindowDays {
		return change, mcp.NewToolResultError(fmt.Sprintf("%s.dates lists %d dates; at most %d", path, len(items), planner.MaxWindowDays))
	}
	for i, item := range items {
		day, errResult := parseDate(fmt.Sprintf("%s.dates[%d]", path, i), item)
		if errResult != nil {
			return change, errResult
		}
		change.Dates = append(change.Dates, day.Time)
	}
	return change, nil
}
