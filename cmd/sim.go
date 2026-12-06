package cmd

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strconv"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/worker/simulation"
	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"
)

// ============================================================================
// `puckdb sim` — simulation pool CLI: create, cancel, status, tail and
// draft (wiki puckdb/simulation.md > "Surfaces"). How far a pool runs is
// set in its config (stopAfter, maxSeasonDays), not driven at run time.
//
// Every command talks to the API server through the GraphQL client, the
// same pattern as `puckdb db init` and friends. The CLI itself is thin:
// argument parsing, YAML-config reading, output formatting; the behavior
// lives in the resolvers and SimPoolWorkflow.
// ============================================================================

func cmdSim() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "sim",
		Short: "Hockey pool simulator",
		Long:  `Create, inspect and cancel simulation pools. Operates against the API server's GraphQL endpoint.`,
	}
	cmd.AddCommand(
		cmdSimCreate(),
		cmdSimCancel(),
		cmdSimStatus(),
		cmdSimTail(),
		cmdSimDraft(),
		cmdSimBatch(),
	)
	return cmd
}

// ----------------------------------------------------------------------------
// create
// ----------------------------------------------------------------------------

func cmdSimCreate() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a new sim pool",
		Long: `Create a new simulation pool from a YAML config file. The
config file is the only input — there are no inline flags for
agents, categories, etc., because pool config is immutable after
creation and lining up an inline-flag schema with the config schema
isn't worth the friction. An invalid config is rejected before the
API is called, with every bad field named.

The simulator supports one scoring and roster shape, the one its
agents are told about: categories G, A, +/-, PIM, PPP, SOG, W, GA,
GAA (each once, any order) and the roster 2 C, 2 LW, 2 RW, 3 D,
1 Util, 2 G, 6 BN, 3 IR. draftRounds runs from 1 to 21 (the roster's
size). An agent's apiBase receives the provider's API key, so
anthropic, openai and google accept only https on their own host
(google requires one); ollama accepts any http(s) URL without
credentials.

How far the pool runs is part of the config too; a running pool
cannot be stepped or paused by hand, only cancelled:

  stopAfter       never (default) | team_name | draft | season
  maxSeasonDays   cap on the season day loop (0 = none)
  startDate       window start, YYYY-MM-DD (default: season start)
  endDate         window end, YYYY-MM-DD (default: season end)

Who sets each team's active lineup is part of the config as well:

  lineupMode      agent (default): each agent sets its lineup with
                  set_lineup | autopilot: every day, after the agents'
                  turns, players whose team has a game scheduled fill
                  the active slots, best season-to-date first; the
                  others go to BN (when BN is full, the rest stay in
                  the active slots left over), IR is untouched, and
                  agents are not offered set_lineup

How often the agents get a roster turn is part of the config too:

  turnCadence     daily (default): a turn every day | weekly: a turn on
                  the window's first day and every 7th day after it;
                  waivers, lineups, stats and standings still run every
                  day. weekly requires lineupMode: autopilot

Whether the agents may research is part of the config as well:

  researchTools   false (default) | true: draft and daily turns also offer
                  read-only tools (search_player, player_game_log,
                  player_stats_to_date, team_schedule, standings_as_of,
                  prior_season_stats; free_agents in daily turns), whose
                  results come only from games before the turn's sim
                  date; team_schedule also lists upcoming games' dates
                  and opponents, never their scores

A pool whose LLM spend reaches maxLlmCostUsdPerPool stops with status
paused. Paused is final: there is no resume; create a new pool.

Example config:

` + simCreateExampleConfig,
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := loadCreateSimPoolInputFromFile(configPath)
			if err != nil {
				return err
			}
			if err := graph.ValidateCreateSimPoolInput(*input); err != nil {
				return err
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			pool, err := client.CreateSimPool(cmd.Context(), input)
			if err != nil {
				return fmt.Errorf("create sim pool: %w", err)
			}
			printCreatedSimPool(cmd.OutOrStdout(), pool.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "",
		"Path to the YAML config file (required)")
	_ = cmd.MarkFlagRequired("config")
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

// simCreateExampleConfig is the example of `sim create --help`, a valid
// config (TestSimCreateExampleConfigIsValid).
const simCreateExampleConfig = `  name: Crapettes Sonnet vs Haiku vs Llama
  season: 20242025
  categories: [G, A, +/-, PIM, PPP, SOG, W, GA, GAA]
  rosterPositions:
    - {slot: C,    count: 2}
    - {slot: LW,   count: 2}
    - {slot: RW,   count: 2}
    - {slot: D,    count: 3}
    - {slot: Util, count: 1}
    - {slot: G,    count: 2}
    - {slot: BN,   count: 6}
    - {slot: IR,   count: 3}
  waiverDays: 2
  draftRounds: 18
  maxLlmCostUsdPerPool: 200.0
  stopAfter: never
  maxSeasonDays: 0
  lineupMode: agent
  turnCadence: daily
  researchTools: false
  agents:
    - provider: anthropic
      model: claude-sonnet-4-6
      strategy: |
        Build a balanced roster across all categories. Avoid one-category
        specialists. Prefer steady veterans over volatile rookies, and keep
        the bench shallow so waiver pickups can rotate in quickly.
    - provider: anthropic
      model: claude-haiku-4-5
      strategy: |
        Punt GA and GAA. Stack high-shot-volume forwards to dominate G,
        A, SOG, and PPP. Stream goalies aggressively for W only — drop
        them between starts.
    - provider: ollama
      model: "llama3.1:8b"
      apiBase: "http://localhost:11434/v1"
      strategy: |
        Target young players entering their breakout window. Tolerate
        inconsistency in exchange for upside, and use the waiver wire
        weekly to chase hot streaks rather than holding underperforming
        stars.`

// loadCreateSimPoolInputFromFile reads + parses the YAML config.
// Pulled out as a non-method function so the test layer can exercise
// it without a Cobra command context.
func loadCreateSimPoolInputFromFile(path string) (*model.CreateSimPoolInput, error) {
	if path == "" {
		return nil, fmt.Errorf("--config is required")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()
	return parseCreateSimPoolInput(f)
}

// parseCreateSimPoolInput decodes YAML from r into the typed input.
// Strict decoding so a typo in the user's config surfaces immediately
// rather than as silently-ignored fields. sigs.k8s.io/yaml honors the
// gqlgen-generated json tags on model.CreateSimPoolInput, so the on-
// disk YAML uses the same field names the GraphQL schema does.
func parseCreateSimPoolInput(r io.Reader) (*model.CreateSimPoolInput, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read sim config: %w", err)
	}
	var input model.CreateSimPoolInput
	if err := yaml.UnmarshalStrict(data, &input); err != nil {
		return nil, fmt.Errorf("decode sim config: %w", err)
	}
	return &input, nil
}

// cmdSimCancel sends RequestCancelWorkflow to the sim's Temporal
// execution. The workflow's deferred cleanup writes status='cancelled'.
func cmdSimCancel() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "cancel <pool-id>",
		Short:   "Cancel the sim (workflow exits with status=cancelled)",
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			poolID, err := parsePoolID(args[0])
			if err != nil {
				return err
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			pool, err := client.CancelSimPool(cmd.Context(), poolID)
			if err != nil {
				return fmt.Errorf("cancel: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "pool_id=%d status=%s\n", pool.ID, pool.Status)
			return nil
		},
	}
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

// parsePoolID converts the positional arg to an int — extracted so
// every pool-id command shares one error message, and the parsing
// logic is unit-testable without a Cobra context.
func parsePoolID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid pool-id %q: %w", s, err)
	}
	if id <= 0 {
		return 0, fmt.Errorf("pool-id must be positive, got %d", id)
	}
	return id, nil
}

// ----------------------------------------------------------------------------
// status
// ----------------------------------------------------------------------------

func cmdSimStatus() *cobra.Command {
	cmd := &cobra.Command{
		Use:     "status <pool-id>",
		Short:   "Show pool summary, progress bar, and standings",
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			poolID, err := parsePoolID(args[0])
			if err != nil {
				return err
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			res, err := client.SimPoolStatus(cmd.Context(), poolID)
			if err != nil {
				return fmt.Errorf("sim status: %w", err)
			}
			renderSimPoolStatus(cmd.OutOrStdout(), res)
			return nil
		},
	}
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

// renderSimPoolStatus prints a four-section status block:
//
//  1. Header: pool ID + name (quoted).
//  2. Summary: aligned key-value block (season, status, sim_date, llm_cost).
//  3. Progress: per-group ASCII bars, or a "not started" notice.
//  4. Next step: status-aware command suggestion.
//  5. Standings: rank + quoted agent name + total roto points.
//
// Pure-function over the response — no I/O dependencies — so tests
// pass an in-memory buffer.
func renderSimPoolStatus(w io.Writer, r *SimPoolStatusResult) {
	if r == nil || r.Pool == nil {
		fmt.Fprintln(w, "(pool not found)")
		return
	}
	pool := r.Pool

	simDate := "(not started)"
	if pool.SimDate != nil {
		simDate = *pool.SimDate
	}
	fmt.Fprintf(w, "Pool %d: %q\n", pool.ID, pool.Name)
	fmt.Fprintf(w, "  season:   %d\n", pool.Season)
	fmt.Fprintf(w, "  status:   %s\n", pool.Status)
	fmt.Fprintf(w, "  sim_date: %s\n", simDate)
	fmt.Fprintf(w, "  llm_cost: $%.2f\n", pool.TotalLlmCostUsd)
	fmt.Fprintf(w, "  stop_after: %s\n", pool.StopAfter)
	fmt.Fprintf(w, "  lineup_mode: %s\n", pool.LineupMode)
	fmt.Fprintf(w, "  turn_cadence: %s\n", pool.TurnCadence)
	fmt.Fprintf(w, "  research_tools: %t\n", pool.ResearchTools)
	if pool.MaxSeasonDays > 0 {
		fmt.Fprintf(w, "  max_season_days: %d\n", pool.MaxSeasonDays)
	}
	if pool.StartDate != nil {
		fmt.Fprintf(w, "  start_date: %s\n", *pool.StartDate)
	}
	if pool.EndDate != nil {
		fmt.Fprintf(w, "  end_date: %s\n", *pool.EndDate)
	}

	fmt.Fprintln(w)
	if r.Progress != nil {
		fmt.Fprintln(w, "Progress:")
		renderProgressGroups(w, r.Progress)
	} else {
		fmt.Fprintln(w, "(no progress reported yet — workflow may not have started)")
	}

	if a := pool.CurrentDraftAction; a != nil {
		fmt.Fprintln(w)
		// AgentID=0 is the pre-shuffle sentinel from currentDraftAction —
		// the pool is in draft status but the workflow hasn't assigned
		// draft positions yet, so we know the size but not who's on the
		// clock. Render the pick coordinate without an agent.
		if a.AgentID == 0 {
			fmt.Fprintf(w, "Drafting: Round %d, Pick %d of %d  (draft order not yet assigned)\n",
				a.Round, a.Pick, a.TotalPicks)
		} else {
			fmt.Fprintf(w, "Drafting: Round %d, Pick %d of %d  →  %s\n",
				a.Round, a.Pick, a.TotalPicks, agentDisplayName(pool.Agents, a.AgentID))
		}
	}

	if hint := nextStepHint(int(pool.ID), simulation.PoolStatus(pool.Status)); hint != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, hint)
	}

	renderStandings(w, pool.Agents)
}

// nextStepHint returns a single line telling the user what to do next
// based on the pool's current status, or empty string if no hint applies.
func nextStepHint(poolID int, status simulation.PoolStatus) string {
	switch status {
	case simulation.PoolStatusDraft, simulation.PoolStatusRunning:
		return fmt.Sprintf("Next: ./puckdb sim tail --pool %d   (watch live) or ./puckdb sim status %d   (snapshot)", poolID, poolID)
	case simulation.PoolStatusPaused:
		return "Simulation paused (cost cap reached). Paused is final, there is no resume: inspect via sim tail; create a new pool to continue."
	case simulation.PoolStatusComplete:
		return "Simulation complete."
	case simulation.PoolStatusCancelled:
		return "Simulation was cancelled."
	default:
		return ""
	}
}

// renderProgressGroups prints one line per group with a small
// ASCII bar. Skipped groups (StartedAt == 0) hidden so a fresh
// pool's "Season" group doesn't show up before the draft completes.
func renderProgressGroups(w io.Writer, p *model.ProgressReport) {
	for _, g := range p.Groups {
		if g.StartedAt == 0 {
			continue
		}
		current, total := progressGroupTotals(g)
		pct := 0.0
		if total > 0 {
			pct = float64(current) / float64(total) * 100
		}
		bar := renderProgressBar(pct, simBarWidth, progressBarASCII)
		fmt.Fprintf(w, "  %-7s %s %d/%d\n", g.Header, bar, current, total)
	}
}

// renderStandings prints "rank. team_name   points" — one line per
// agent, sorted by total roto points descending. Ties broken by team
// name ascending for determinism. team_name is set by the Phase 0
// PickTeamName activity; when still empty (pre-draft or workflow
// died early) we render "agent #<id>" so each row still has a stable
// identifier.
func renderStandings(w io.Writer, agents []*model.SimAgent) {
	if len(agents) == 0 {
		return
	}
	sorted := make([]*model.SimAgent, len(agents))
	copy(sorted, agents)
	sort.Slice(sorted, func(i, j int) bool {
		if sorted[i].TotalRotoPoints != sorted[j].TotalRotoPoints {
			return sorted[i].TotalRotoPoints > sorted[j].TotalRotoPoints
		}
		return sorted[i].TeamName < sorted[j].TeamName
	})
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Standings:")
	for i, a := range sorted {
		name := a.TeamName
		if name == "" {
			name = fmt.Sprintf("agent #%d", a.ID)
		}
		fmt.Fprintf(w, "  %d. %-26s  %6.1f\n", i+1, fmt.Sprintf("%q", name), a.TotalRotoPoints)
	}
}

// agentDisplayName resolves an agent ID to its display name (team_name
// when set, "agent #<id>" otherwise). Pulled from the SimPool.agents
// array that the caller has already fetched — the GraphQL API returns
// agent IDs and lets the client do the display join.
func agentDisplayName(agents []*model.SimAgent, agentID int) string {
	for _, a := range agents {
		if a.ID == agentID {
			if a.TeamName != "" {
				return a.TeamName
			}
			return fmt.Sprintf("agent #%d", a.ID)
		}
	}
	return fmt.Sprintf("agent #%d", agentID)
}

// simBarWidth is the character width of the ASCII progress bar in
// the status output. 20 is wide enough to give each percentage point
// at least one character at 90% completion, narrow enough to fit on
// a typical terminal alongside the count text.
const simBarWidth = 20

// printCreatedSimPool prints pool_id and workflow_id lines for scripts to
// capture. The workflow ID is the one the API started for the pool.
func printCreatedSimPool(w io.Writer, poolID int) {
	fmt.Fprintf(w, "pool_id=%d\nworkflow_id=%s\n", poolID, simulation.WorkflowIDForPool(int32(poolID)))
}
