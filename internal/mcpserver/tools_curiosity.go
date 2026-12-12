package mcpserver

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/curiosity"
)

// The historical curiosity tools (internal/curiosity, definitions on wiki
// puckdb/plans/curiosity-question-families.md): comebacks, streaks,
// first-shot goals, stat lines and milestones. Every answer starts with a
// header line (family version, scope, cutoff, coverage, page), then the
// family's definition and any warning as comment lines, then CSV sections
// whose rows carry their source games. Query values are validated by
// internal/curiosity itself before any SQL runs; the tools only parse
// argument types and bounds.

// CuriosityReader answers the curiosity families (curiosity.PGStore).
type CuriosityReader interface {
	Comebacks(context.Context, curiosity.ComebackQuery) (curiosity.ComebackAnswer, error)
	TeamStreaks(context.Context, curiosity.TeamStreakQuery) (curiosity.TeamStreakAnswer, error)
	PlayerStreaks(context.Context, curiosity.PlayerStreakQuery) (curiosity.PlayerStreakAnswer, error)
	FirstShots(context.Context, curiosity.FirstShotQuery) (curiosity.FirstShotAnswer, error)
	PlayerFirstShots(context.Context, curiosity.PlayerFirstShotQuery) (curiosity.PlayerFirstShotAnswer, error)
	StatLines(context.Context, curiosity.StatLineQuery) (curiosity.StatLineAnswer, error)
	Milestones(context.Context, curiosity.MilestoneQuery) (curiosity.MilestoneAnswer, error)
	PlayerMilestones(context.Context, curiosity.PlayerMilestoneQuery) (curiosity.PlayerMilestoneAnswer, error)
	UpcomingMilestones(context.Context, curiosity.UpcomingQuery) (curiosity.UpcomingAnswer, error)
}

const (
	// curiosityDefaultLimit is the page size when a call sets none.
	curiosityDefaultLimit = 25
	// curiosityMaxPageLimit is the largest page one call lists.
	curiosityMaxPageLimit = 100
	// curiosityRateDigits is the significant digits of rates (first-shot
	// goals, rarity): a rare stat line's rarity is far below 0.0001.
	curiosityRateDigits = 4
	// curiosityRateBits is the float size of the rates.
	curiosityRateBits = 64
	// seasonIDStep separates two consecutive season IDs (20232024 → 20242025).
	seasonIDStep = 10001
	// noneValue is the header value of an empty list.
	noneValue = "none"

	curiosityGameTypeArg = "game_type"
	curiosityKindArg     = "kind"
	curiosityPositionArg = "position"
	curiosityOutcomeArg  = "outcome"
	curiosityStatArg     = "stat"
	curiosityGameTypeDoc = "regular_season (default) or playoffs; never mixed"
)

// Integer arguments shared by the curiosity tools.
var (
	curiosityFromSeasonParam = intArg{name: "from_season", min: firstNHLSeasonID, max: lastSeasonID}
	curiosityToSeasonParam   = intArg{name: "to_season", min: firstNHLSeasonID, max: lastSeasonID}
	curiosityLimitParam      = intArg{name: "limit", min: 1, max: curiosityMaxPageLimit}
	curiosityOffsetParam     = intArg{name: "offset", min: 0, max: curiosity.MaxLimit - 1}
	opponentIDParam          = intArg{name: "opponent_id", min: minimumPositiveInteger, max: maxExactJSONInteger}
)

// registerCuriosityTools adds the historical curiosity tools.
func registerCuriosityTools(srv *server.MCPServer, reader CuriosityReader) {
	srv.AddTools(comebacksTool(reader), teamStreaksTool(reader), playerStreaksTool(reader),
		teamFirstShotsTool(reader), playerFirstShotsTool(reader), statLinesTool(reader),
		milestonesTool(reader), playerMilestonesTool(reader), upcomingMilestonesTool(reader))
}

// scopeOptions are the arguments of a tool reading a season range.
func scopeOptions() []mcp.ToolOption {
	return []mcp.ToolOption{
		mcp.WithString(curiosityGameTypeArg, mcp.Description(curiosityGameTypeDoc)),
		mcp.WithNumber(curiosityFromSeasonParam.name, mcp.Required(),
			mcp.Description("First season ID of the range, inclusive, e.g. 19171918 for all of NHL history")),
		mcp.WithNumber(curiosityToSeasonParam.name, mcp.Required(),
			mcp.Description("Last season ID of the range, inclusive, e.g. 20252026")),
	}
}

// pageOptions are the limit and offset arguments.
func pageOptions() []mcp.ToolOption {
	return []mcp.ToolOption{
		mcp.WithNumber(curiosityLimitParam.name, mcp.Description(fmt.Sprintf(
			"Results per page, default %d, maximum %d", curiosityDefaultLimit, curiosityMaxPageLimit))),
		mcp.WithNumber(curiosityOffsetParam.name, mcp.Description(fmt.Sprintf(
			"Results to skip (next_offset of the previous page); offset + limit at most %d", curiosity.MaxLimit))),
	}
}

// newCuriosityTool builds a tool from its description and option groups.
func newCuriosityTool(name, description string, groups ...[]mcp.ToolOption) mcp.Tool {
	opts := []mcp.ToolOption{mcp.WithDescription(description)}
	for _, group := range groups {
		opts = append(opts, group...)
	}
	return mcp.NewTool(name, opts...)
}

// readGameType reads the optional game type (default regular season).
func readGameType(req mcp.CallToolRequest) (curiosity.GameType, *mcp.CallToolResult) {
	gameType, errResult := regularOrPlayoffsGameType(req, curiosityGameTypeArg)
	return curiosity.GameType(gameType), errResult
}

// readScope reads the game type and season range and validates them.
func readScope(req mcp.CallToolRequest) (curiosity.Scope, *mcp.CallToolResult) {
	gameType, errResult := readGameType(req)
	if errResult != nil {
		return curiosity.Scope{}, errResult
	}
	from, errResult := requireInt[int32](req, curiosityFromSeasonParam)
	if errResult != nil {
		return curiosity.Scope{}, errResult
	}
	to, errResult := requireInt[int32](req, curiosityToSeasonParam)
	if errResult != nil {
		return curiosity.Scope{}, errResult
	}
	scope := curiosity.Scope{GameType: gameType, FromSeason: int(from), ToSeason: int(to)}
	if err := scope.Validate(); err != nil {
		return scope, mcp.NewToolResultError(err.Error())
	}
	return scope, nil
}

// readUpperString reads an optional string argument, trimmed and upper case.
func readUpperString(req mcp.CallToolRequest, name string) (string, *mcp.CallToolResult) {
	text, errResult := optionalString(req, name)
	return strings.ToUpper(strings.TrimSpace(text)), errResult
}

// readLowerString reads an optional string argument, trimmed and lower case.
func readLowerString(req mcp.CallToolRequest, name string) (string, *mcp.CallToolResult) {
	text, errResult := optionalString(req, name)
	return strings.ToLower(strings.TrimSpace(text)), errResult
}

// curiosityPage is the window of a ranked answer one call lists: the store
// ranks offset+limit results, the tool lists the last limit of them, so
// ranks and the tie count at the window's end stay the store's.
type curiosityPage struct {
	limit, offset int
}

// readPage reads limit and offset; their sum is at most curiosity.MaxLimit.
func readPage(req mcp.CallToolRequest) (curiosityPage, *mcp.CallToolResult) {
	limit, errResult := intOrDefault(req, curiosityLimitParam, curiosityDefaultLimit)
	if errResult != nil {
		return curiosityPage{}, errResult
	}
	offset, errResult := intOrDefault(req, curiosityOffsetParam, 0)
	if errResult != nil {
		return curiosityPage{}, errResult
	}
	page := curiosityPage{limit: int(limit), offset: int(offset)}
	if page.storeLimit() > curiosity.MaxLimit {
		return page, mcp.NewToolResultError(fmt.Sprintf(
			"offset %d + limit %d is above %d: only the first %d results can be listed, narrow the filters instead",
			page.offset, page.limit, curiosity.MaxLimit, curiosity.MaxLimit))
	}
	return page, nil
}

// storeLimit is the number of results the store ranks for the page.
func (p curiosityPage) storeLimit() int { return p.offset + p.limit }

// window keeps the page's results of what the store listed.
func window[T any](rows []T, p curiosityPage) []T {
	if p.offset >= len(rows) {
		return nil
	}
	return rows[p.offset:]
}

// addPage writes how the list was cut: the total before any limit, the
// window, the unlisted results tied with the last listed one and, when more
// can be listed, the next offset.
func addPage(h *metadataHeader, page curiosity.Page, p curiosityPage, listed int) {
	h.add("total", page.Total)
	h.add("offset", p.offset)
	h.add("listed", listed)
	h.add("more_at_last_rank", page.MoreAtLastRank)
	if next := p.offset + listed; next < min(page.Total, curiosity.MaxLimit) {
		h.add("next_offset", next)
	}
	if page.Total > curiosity.MaxLimit {
		h.add("max_listable", curiosity.MaxLimit)
	}
}

// addCoverage writes what an answer read: cutoff, final and eligible
// games, exclusions by reason and the seasons with none eligible.
func addCoverage(h *metadataHeader, c curiosity.Coverage) {
	h.add("cutoff", dateOrNone(c.Cutoff))
	h.add("final_games", c.FinalGames)
	h.add("eligible_games", c.EligibleGames)
	h.add("excluded", exclusionsText(c.Excluded))
	h.add("unsupported_seasons", seasonRanges(c.UnsupportedSeasons))
}

// exclusionsText is "reason:games,reason:games", or none.
func exclusionsText(excluded []curiosity.Exclusion) string {
	if len(excluded) == 0 {
		return noneValue
	}
	parts := make([]string, len(excluded))
	for i, e := range excluded {
		parts[i] = fmt.Sprintf("%s:%d", e.Reason, e.Games)
	}
	return strings.Join(parts, ",")
}

// seasonRanges writes sorted season IDs as ranges of consecutive seasons
// ("19171918-19961997,20042005"), or none.
func seasonRanges(seasons []int) string {
	if len(seasons) == 0 {
		return noneValue
	}
	var parts []string
	start := seasons[0]
	for i := 1; i <= len(seasons); i++ {
		if i < len(seasons) && seasons[i] == seasons[i-1]+seasonIDStep {
			continue
		}
		end := seasons[i-1]
		if end == start {
			parts = append(parts, strconv.Itoa(start))
		} else {
			parts = append(parts, fmt.Sprintf("%d-%d", start, end))
		}
		if i < len(seasons) {
			start = seasons[i]
		}
	}
	return strings.Join(parts, ",")
}

// dateOrNone formats a date, or none for the zero time.
func dateOrNone(t time.Time) string {
	if t.IsZero() {
		return noneValue
	}
	return t.Format(time.DateOnly)
}

// rateText rounds a rate to curiosityRateDigits significant digits.
func rateText(rate float64) string {
	return strconv.FormatFloat(rate, 'g', curiosityRateDigits, curiosityRateBits)
}

// scoreText is "own-opponent".
func scoreText(own, opponent int) string { return fmt.Sprintf("%d-%d", own, opponent) }

// curiosityAnswer is one tool answer: the header, comment lines
// (definition, warnings) and CSV sections.
type curiosityAnswer struct {
	header   metadataHeader
	notes    []string
	sections []string
}

// newCuriosityAnswer starts an answer with the family and its version.
func newCuriosityAnswer(family, version string) *curiosityAnswer {
	a := &curiosityAnswer{}
	a.header.add("family", family)
	a.header.add("version", version)
	return a
}

// addScope writes the game type and season range.
func (a *curiosityAnswer) addScope(scope curiosity.Scope) {
	a.header.add("game_type", scope.GameType)
	a.header.add("from_season", scope.FromSeason)
	a.header.add("to_season", scope.ToSeason)
}

// note adds one comment line.
func (a *curiosityAnswer) note(format string, args ...any) {
	a.notes = append(a.notes, fmt.Sprintf(format, args...))
}

// section adds one CSV section.
func (a *curiosityAnswer) section(title string, rows any) error {
	text, err := csvSection(title, rows)
	if err != nil {
		return err
	}
	a.sections = append(a.sections, text)
	return nil
}

// result renders the answer.
func (a *curiosityAnswer) result() *mcp.CallToolResult {
	var b strings.Builder
	b.WriteString(a.header.String())
	b.WriteString("\n")
	for _, n := range a.notes {
		b.WriteString(commentPrefix + n + "\n")
	}
	for _, s := range a.sections {
		b.WriteString(s)
	}
	return mcp.NewToolResultText(b.String())
}

// curiosityHandler adapts a tool body returning an answer to an MCP
// handler: an argument problem is the tool error the body returned, a
// store error (a refused query value included) becomes a tool error.
func curiosityHandler(body func(context.Context, mcp.CallToolRequest) (*curiosityAnswer, *mcp.CallToolResult, error)) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		answer, errResult, err := body(ctx, req)
		if errResult != nil {
			return errResult, nil
		}
		if err != nil {
			return mcp.NewToolResultError(err.Error()), nil
		}
		return answer.result(), nil
	}
}
