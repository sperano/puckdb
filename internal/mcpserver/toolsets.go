package mcpserver

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/sperano/puckdb/internal/draftrank"
	"github.com/sperano/puckdb/internal/news"
)

// Toolset names a group of tools one server instance exposes, so public NHL
// data, private Yahoo league data and third-party news can be served to
// different clients.
type Toolset string

const (
	// ToolsetNHL holds the public NHL data tools.
	ToolsetNHL Toolset = "nhl"
	// ToolsetYahoo holds the Yahoo fantasy league tools: league names,
	// managers, rosters, matchups, draft results, draft ranking state and
	// the draft rankings themselves.
	ToolsetYahoo Toolset = "yahoo"
	// ToolsetNews holds the player news tools: news source coverage (which
	// sources are fresh, failing, stale or missing) and validated news events,
	// one player's or the most recent across the NHL; the two event tools
	// include short quotes of the third-party articles behind them. They
	// concern NHL players and are not scoped to a Yahoo league, but they are
	// kept out of nhl so an instance serves quoted article text only when
	// asked to.
	ToolsetNews Toolset = "news"
)

// allToolsets lists every toolset in canonical order; registration and the
// server name follow it whatever order the flag gave.
var allToolsets = []Toolset{ToolsetNHL, ToolsetYahoo, ToolsetNews}

const (
	// toolsetListSeparator separates toolsets in --mcp-toolsets.
	toolsetListSeparator = ","
	// serverNamePrefix starts every server name; the toolsets follow it.
	serverNamePrefix = "puckdb"
	// serverNameSeparator joins the prefix and toolset names.
	serverNameSeparator = "-"
)

// Options selects what one MCP server instance serves.
type Options struct {
	// Toolsets lists the tool groups to register, in canonical order.
	Toolsets []Toolset
	// YahooLeagues lists the Yahoo league keys the yahoo toolset serves;
	// empty serves every league.
	YahooLeagues []string
	// Draft is the draft ranking read path the yahoo toolset's draft tools
	// share with GraphQL and the CLI; required with the yahoo toolset.
	Draft *draftrank.Service
	// WeeklyPlans ranks a team's weekly roster plans
	// (get_yahoo_weekly_plan, weekplan.Service); required with the yahoo
	// toolset.
	WeeklyPlans WeeklyPlanner
	// Trades evaluates proposed trades (get_yahoo_trade_evaluation,
	// tradecompare.Service); required with the yahoo toolset.
	Trades TradeComparer
	// MatchupScenarios compares a team's matchup odds under roster moves
	// (get_yahoo_matchup_scenarios, matchupodds.Limited); required with the
	// yahoo toolset.
	MatchupScenarios MatchupScenarioRunner
	// PlayerFeatures is the precomputed player feature read path
	// (playerfeature.PGStore) of the nhl toolset's get_player_features;
	// required with the nhl toolset.
	PlayerFeatures PlayerFeatureReader
	// UsageAlerts is the player change radar's precomputed alert read path
	// (usagealert.PGStore) of the nhl toolset's get_player_usage_alerts and
	// get_team_usage_alerts; required with the nhl toolset.
	UsageAlerts UsageAlertReader
	// Similarity is the explained player-season explorer of the nhl toolset.
	Similarity SimilarityExplorer
	// Chemistry is the descriptive teammate-network explorer of the nhl toolset.
	Chemistry ChemistryExplorer
	// XG is the precomputed shot-map and quality read path.
	XG XGReader
	// Curiosity answers the historical curiosity families
	// (curiosity.PGStore, tools_curiosity*.go); required with the nhl
	// toolset.
	Curiosity CuriosityReader
	// NewsSources are the enabled news sources the news toolset's news
	// coverage tool reports on; empty registers the tool with no sources,
	// so it reports no rows.
	NewsSources []news.Source
}

// HasToolset reports whether opts registers ts.
func (o Options) HasToolset(ts Toolset) bool {
	return slices.Contains(o.Toolsets, ts)
}

// validate rejects options NewServer cannot serve.
func (o Options) validate() error {
	if len(o.Toolsets) == 0 {
		return errors.New("no toolset selected")
	}
	for _, ts := range o.Toolsets {
		if !slices.Contains(allToolsets, ts) {
			return fmt.Errorf("unknown toolset %q (valid: %s)", ts, validToolsetNames())
		}
	}
	if o.HasToolset(ToolsetNHL) && o.PlayerFeatures == nil {
		return fmt.Errorf("the %s toolset needs a player feature reader", ToolsetNHL)
	}
	if o.HasToolset(ToolsetNHL) && o.UsageAlerts == nil {
		return fmt.Errorf("the %s toolset needs a usage alert reader", ToolsetNHL)
	}
	if o.HasToolset(ToolsetNHL) && o.Similarity == nil {
		return fmt.Errorf("the %s toolset needs a similarity explorer", ToolsetNHL)
	}
	if o.HasToolset(ToolsetNHL) && o.Chemistry == nil {
		return fmt.Errorf("the %s toolset needs a chemistry explorer", ToolsetNHL)
	}
	if o.HasToolset(ToolsetNHL) && o.XG == nil {
		return fmt.Errorf("the %s toolset needs an xg reader", ToolsetNHL)
	}
	if o.HasToolset(ToolsetNHL) && o.Curiosity == nil {
		return fmt.Errorf("the %s toolset needs a curiosity reader", ToolsetNHL)
	}
	if o.HasToolset(ToolsetYahoo) && o.Draft == nil {
		return fmt.Errorf("the %s toolset needs a draft ranking service", ToolsetYahoo)
	}
	if o.HasToolset(ToolsetYahoo) && o.WeeklyPlans == nil {
		return fmt.Errorf("the %s toolset needs a weekly planner", ToolsetYahoo)
	}
	if o.HasToolset(ToolsetYahoo) && o.Trades == nil {
		return fmt.Errorf("the %s toolset needs a trade comparer", ToolsetYahoo)
	}
	if o.HasToolset(ToolsetYahoo) && o.MatchupScenarios == nil {
		return fmt.Errorf("the %s toolset needs a matchup scenario runner", ToolsetYahoo)
	}
	return nil
}

// ParseToolsets reads a comma-separated toolset list such as "nhl,news".
// Names are case-insensitive and may repeat; the result is deduplicated and
// in canonical order. An empty list is an error: a server without tools is
// a misconfiguration.
func ParseToolsets(list string) ([]Toolset, error) {
	selected := make(map[Toolset]bool)
	for _, field := range strings.Split(list, toolsetListSeparator) {
		name := Toolset(strings.ToLower(strings.TrimSpace(field)))
		if name == "" {
			continue
		}
		if !slices.Contains(allToolsets, name) {
			return nil, fmt.Errorf("unknown toolset %q (valid: %s)", strings.TrimSpace(field), validToolsetNames())
		}
		selected[name] = true
	}
	var toolsets []Toolset
	for _, ts := range allToolsets {
		if selected[ts] {
			toolsets = append(toolsets, ts)
		}
	}
	if len(toolsets) == 0 {
		return nil, fmt.Errorf("no toolset selected (valid: %s)", validToolsetNames())
	}
	return toolsets, nil
}

// ServerName is the MCP server name for toolsets, e.g. "puckdb-nhl",
// "puckdb-yahoo" or "puckdb-nhl-news", so clients list instances apart.
func ServerName(toolsets []Toolset) string {
	parts := []string{serverNamePrefix}
	for _, ts := range toolsets {
		parts = append(parts, string(ts))
	}
	return strings.Join(parts, serverNameSeparator)
}

func validToolsetNames() string {
	names := make([]string, len(allToolsets))
	for i, ts := range allToolsets {
		names[i] = string(ts)
	}
	return strings.Join(names, ", ")
}
