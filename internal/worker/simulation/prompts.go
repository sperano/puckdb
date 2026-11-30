package simulation

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// systemPromptTemplate is the agents' system prompt (wiki puckdb/simulation.md
// > "Agent turns"). Placeholders — {strategy}, {N}, {lineup_rules}
// (agentLineupRules or autopilotLineupRules), {turn_rules} (empty, or
// weeklyTurnRules) and {turn_when} (inside autopilotLineupRules). We use plain
// string substitution rather than text/template so a casual reader
// doesn't have to learn template syntax to verify the rendered text.
//
// No {name} placeholder: the agent's identity is its strategy, not a
// self-referential label. (An earlier version of this prompt opened
// with "You are <name>, an AI fantasy hockey manager…" — the agent's
// team_name only exists after Phase 0 PickTeamName completes, and
// referencing it here would invalidate Anthropic's prompt cache once
// the name is picked.)
//
// IMPORTANT: this string MUST be byte-stable across every call for a
// given (agent, pool). Anthropic's prompt cache invalidates on the
// slightest change. Don't add today's date, the day count, or the
// current standings here — those go in the daily/draft context message
// (the non-cacheable suffix).
// v1FixedCategories / v1FixedRoster pin the "9 roto categories" line and
// the "Roster: ..." line hard-coded into systemPromptTemplate below. The
// simulator supports exactly this one scoring/roster shape: the prompt is
// not built from PoolConfig.Categories / PoolConfig.RosterPositions, and
// pool creation rejects any other shape (ValidateCategories,
// ValidateRosterPositions in pool_contract.go), so the prompt and the
// validators always describe the same roster. TestV1FixedRosterMatchesPrompt
// fails if either constant is edited without updating systemPromptTemplate
// (or vice versa).
var v1FixedCategories = []string{"G", "A", "+/-", "PIM", "PPP", "SOG", "W", "GA", "GAA"}

var v1FixedRoster = map[RosterSlot]int{
	SlotC:    2,
	SlotLW:   2,
	SlotRW:   2,
	SlotD:    3,
	SlotUtil: 1,
	SlotG:    2,
	SlotBN:   6,
	SlotIR:   3,
}

const systemPromptTemplate = `You are an AI fantasy hockey manager in a {N}-team rotisserie pool.
Your strategy: {strategy}

Rules:
- 9 roto categories: G, A, +/-, PIM, PPP, SOG, W, GA (lower=better), GAA (lower=better)
- Roster: 2C, 2LW, 2RW, 3D, 1Util, 2G active | 6BN bench | 3IR
- Only active players who appear in a game's boxscore accumulate stats
- Players can fill slots matching their NHL position (C, LW, RW, D, or G), or Util (any skater), or BN/IR
- Goalies can only fill G, BN, or IR slots (no Util)
{lineup_rules}{turn_rules}

Free agents (never owned or cleared waivers) can be picked up instantly with add_player.
Recently dropped players are on waivers — use claim_player to file a claim. Claims are
resolved after the waiver period; highest waiver priority wins contested claims.
Dropped players go on waivers and become free agents if unclaimed.
Your open claims are listed in the daily context under "your_pending_claims" — do not
file another claim for a player you already have a pending claim on.

You have a persistent notes field that carries over between days. Use update_notes to
record strategic observations, plans, or reminders for yourself. Your current notes
(if any) are shown in the context under "your_notes". Keep notes under 50,000 bytes
(roughly 50,000 ASCII characters) — the entire field is included in every daily prompt,
so verbose notes increase your input cost on every call. Treat it as scratchpad, not
journal: prefer terse, current strategy over long history.`

// agentLineupRules is the {lineup_rules} block of a pool whose agents
// set their own lineups (LineupModeAgent).
const agentLineupRules = `- Active slots are NOT required to be filled. You may leave any active slot empty (or bench every player) as a punting strategy — empty slots simply earn 0 in their categories that day. No minimum-active-slot rule is enforced.

You will be shown the current game state each day. You may adjust your lineup,
add/drop free agents, or do nothing if you're satisfied. If you have no changes
to make, just explain your reasoning — no tool calls needed.

Every action tool (draft_player, set_lineup, add_player, claim_player, drop_player) requires
a "reason" argument: one short sentence (≤200 chars) explaining the move. The reason is
logged per-action so a human can later understand your in-the-moment thinking.

Tool calls are processed in order: adds/drops/claims first, then lineup changes, then notes.
Lineup moves within set_lineup are applied in array order (not atomically).
If you move a player to an occupied slot, the displaced player goes to bench automatically.`

// autopilotLineupRules is the {lineup_rules} block of a pool whose
// lineups the lineup autopilot sets (LineupModeAutopilot): the agent has
// no set_lineup tool, so the prompt says who sets the lineup instead.
const autopilotLineupRules = `- Your lineup is set automatically every day, after every team's turn: players whose
  team has a game scheduled that day fill the active slots (C, LW, RW, D, Util, G), best
  season-to-date first; the others go to BN. IR is never touched. You cannot set the lineup
  yourself; plays_today in your roster shows who has a game today.

You will be shown the current game state {turn_when}. You may add/drop free agents,
claim players on waivers, or do nothing if you're satisfied. If you have no changes
to make, just explain your reasoning — no tool calls needed.

Every action tool (draft_player, add_player, claim_player, drop_player) requires
a "reason" argument: one short sentence (≤200 chars) explaining the move. The reason is
logged per-action so a human can later understand your in-the-moment thinking.

Tool calls are processed in order: adds/drops/claims first, then notes.
Added and claimed players land on BN; the automatic lineup moves them into active slots.`

// BuildSystemPrompt fills the system-prompt template for a single agent.
// The result is byte-stable for fixed inputs, which is what makes the
// Anthropic prompt cache hit on every call past the first.
//
// numTeams comes from PoolConfig.NumTeams. agent.Strategy comes from
// AgentConfig. Empty strategy is allowed — the line just reads
// "Your strategy:" with nothing after, which is harmless.
//
// mode picks the lineup block: an autopilot pool's agents are told the
// lineup is automatic and are not told about set_lineup. cadence adds
// the weekly-turn block (weeklyTurnRules) to a TurnCadenceWeekly pool's
// prompt; a daily pool's prompt has none.
func BuildSystemPrompt(agent AgentConfig, numTeams int, mode LineupMode, cadence TurnCadence) string {
	rules := agentLineupRules
	if mode == LineupModeAutopilot {
		rules = autopilotLineupRules
	}
	turnRules, turnWhen := "", "each day"
	if cadence == TurnCadenceWeekly {
		turnRules, turnWhen = weeklyTurnRules, "at each of your weekly turns"
	}
	r := strings.NewReplacer(
		"{strategy}", agent.Strategy,
		"{N}", fmt.Sprintf("%d", numTeams),
		"{lineup_rules}", rules,
		"{turn_rules}", turnRules,
	)
	return strings.ReplaceAll(r.Replace(systemPromptTemplate), "{turn_when}", turnWhen)
}

// ============================================================================
// Daily prompt — the non-cacheable suffix sent on every per-day turn.
// ============================================================================

// CategoryStanding is the {value, rank} pair the LLM sees per category
// per agent. Value is float64 for both counting categories (G, A, SOG,
// ...) and rate categories (GAA) — the sole production constructor
// (loadStandingsRows in context_activity.go) reads sim_standings.value
// via numericToFloat regardless of category, so there's no int/float
// split to preserve at this type. encoding/json renders a whole-number
// float64 the same as an int (e.g. 45, not 45.0), so the LLM-facing
// JSON is unchanged by this being concrete rather than `any`.
type CategoryStanding struct {
	Value float64 `json:"value"`
	Rank  float64 `json:"rank"`
}

// StandingRow is one row of the daily standings table. Field order is
// fixed: agent, is_you, the 6 skater cats, the 3 goalie cats,
// total_roto_pts. The LLM doesn't care about order, but stable order
// keeps prompt diffs across days reviewable.
type StandingRow struct {
	Agent        string           `json:"agent"`
	IsYou        bool             `json:"is_you"`
	G            CategoryStanding `json:"G"`
	A            CategoryStanding `json:"A"`
	PlusMinus    CategoryStanding `json:"+/-"`
	PIM          CategoryStanding `json:"PIM"`
	PPP          CategoryStanding `json:"PPP"`
	SOG          CategoryStanding `json:"SOG"`
	W            CategoryStanding `json:"W"`
	GA           CategoryStanding `json:"GA"`
	GAA          CategoryStanding `json:"GAA"`
	TotalRotoPts float64          `json:"total_roto_pts"`
}

// SkaterStats and GoalieStats are the recurring per-window stat blocks
// used in roster rows and free-agent rows. Categories match the 6/3
// roto split.
type SkaterStats struct {
	G         int `json:"G"`
	A         int `json:"A"`
	PlusMinus int `json:"+/-"`
	PIM       int `json:"PIM"`
	PPP       int `json:"PPP"`
	SOG       int `json:"SOG"`
}

type GoalieStats struct {
	W   int     `json:"W"`
	GA  int     `json:"GA"`
	GAA float64 `json:"GAA"`
}

// RosterRow describes one player on the agent's roster. Last7 and
// Season are `any` so the JSON output naturally renders SkaterStats vs
// GoalieStats based on what the activity stuffed in. Activities are
// expected to put a SkaterStats in for skaters and a GoalieStats in for
// goalies; mixing is invalid and would confuse the LLM.
//
// Evaluated (2026-07) and deliberately kept `any` rather than a generic
// RosterRow[T Stats] or splitting into RosterRow/GoalieRosterRow:
//   - []RosterRow (YourRoster) genuinely holds a heterogeneous mix of
//     skaters and goalies in ONE slice — TestBuildDailyPrompt_RoundTripsAndPreservesSpecialKeys
//     pins exactly this ("Heterogeneous Last7/Season ... must marshal
//     differently within the same array"). A generic parameter is
//     per-slice, not per-element, so RosterRow[T] can't express this
//     without splitting into two slices — which cascades into every
//     construction site: context_activity.go AND draft.go / workflow.go
//     (DraftablePlayer.LastSeason has the same shape, same reason).
//   - Concrete strengthening was safe for CategoryStanding.Value above
//     (single homogeneous field, one producer) but does not apply here.
type RosterRow struct {
	Player         string     `json:"player"`
	ID             int64      `json:"id"`
	NHLPosition    string     `json:"nhl_position"`
	Slot           RosterSlot `json:"slot"`
	Team           string     `json:"team"`
	PlaysToday     bool       `json:"plays_today"`
	GamesNext7Days int        `json:"games_next_7_days"`
	Last7          any        `json:"last_7"`
	Season         any        `json:"season"`
}

// ScheduleGameRow is one entry in todays_schedule. The LLM uses
// goals_per_game as a coarse offense/defense rating so it can decide
// whether to start a goalie facing a weak offense.
type ScheduleGameRow struct {
	Game             string  `json:"game"`
	HomeGoalsPerGame float64 `json:"home_goals_per_game"`
	AwayGoalsPerGame float64 `json:"away_goals_per_game"`
}

// FreeAgentSkaterCandidate / FreeAgentGoalieCandidate carry everything
// the LLM sees per FA row. RecentScore is populated by RankFreeAgentXxx
// before the prompt is built — callers must NOT set it manually.
type FreeAgentSkaterCandidate struct {
	Player         string      `json:"player"`
	ID             int64       `json:"id"`
	NHLPosition    string      `json:"nhl_position"`
	Team           string      `json:"team"`
	PlaysToday     bool        `json:"plays_today"`
	GamesNext7Days int         `json:"games_next_7_days"`
	Last7          SkaterStats `json:"last_7"`
	Season         SkaterStats `json:"season"`
	RecentScore    int         `json:"recent_score"`
}

type FreeAgentGoalieCandidate struct {
	Player         string      `json:"player"`
	ID             int64       `json:"id"`
	NHLPosition    string      `json:"nhl_position"`
	Team           string      `json:"team"`
	PlaysToday     bool        `json:"plays_today"`
	GamesNext7Days int         `json:"games_next_7_days"`
	Last7          GoalieStats `json:"last_7"`
	Season         GoalieStats `json:"season"`
	RecentScore    int         `json:"recent_score"`
	// RecentTOI is the goalie's last-7-day ice time in seconds. It is
	// rendered into the prompt so the model can tell an idle goalie
	// (0 seconds, hence the 0.00 recent GAA) from one who actually
	// played; RankFreeAgentGoalies uses the same signal to rank idle
	// goalies below those who played.
	RecentTOI int `json:"recent_toi"`
}

// TopFreeAgents holds the two pre-ranked sub-arrays the LLM sees.
// Skaters and goalies are kept separate so the LLM can scan positional
// needs without filtering.
type TopFreeAgents struct {
	Skaters []FreeAgentSkaterCandidate `json:"skaters"`
	Goalies []FreeAgentGoalieCandidate `json:"goalies"`
}

// DailyAnalysis is the summary the activity pre-computes for the LLM —
// strong/weak categories, bench-vs-active mismatches, open-spot count.
// The LLM could derive these itself but spending tokens on derivation
// is wasteful when one Postgres query gives the same answer.
type DailyAnalysis struct {
	StrongCategories             []string `json:"strong_categories"`
	WeakCategories               []string `json:"weak_categories"`
	BenchPlayersPlayingToday     []string `json:"bench_players_playing_today"`
	ActivePlayersNotPlayingToday []string `json:"active_players_not_playing_today"`
	OpenRosterSpots              int      `json:"open_roster_spots"`
	RosterFull                   bool     `json:"roster_full"`
}

// PendingClaimRow is one open waiver claim the agent has already
// filed. Shown so the agent doesn't file a duplicate claim — a second
// claim_player on the same player is rejected as an action error.
type PendingClaimRow struct {
	Player     string `json:"player"`
	ID         int64  `json:"id"`
	ResolvesOn string `json:"resolves_on"`
	DropPlayer string `json:"drop_player,omitempty"`
}

// WaiverPlayerRow is one player currently in their waiver-clearing
// window. Shown so the agent can file a claim_player against a real
// player id — the working state (ManageRosterInput.OnWaivers) and the
// validator both key off that id, so without this block the agent
// would have to invent one. ClearsOn is the date the window ends.
type WaiverPlayerRow struct {
	Player      string `json:"player"`
	ID          int64  `json:"id"`
	NHLPosition string `json:"nhl_position"`
	ClearsOn    string `json:"clears_on"`
}

// DailyPromptInput is the full set of fields rendered into the
// per-day context message. Keep field order matching the JSON example
// in the rendered prompt (wiki puckdb/simulation.md > "Daily context"
// lists the blocks).
type DailyPromptInput struct {
	Day string `json:"day"`
	// NextTurn is the date of the agent's next turn, set in a
	// TurnCadenceWeekly pool only (a daily pool's next turn is tomorrow),
	// and left out at the pool's last turn.
	NextTurn       string            `json:"next_turn,omitempty"`
	Standings      []StandingRow     `json:"standings"`
	YourRoster     []RosterRow       `json:"your_roster"`
	TodaysSchedule []ScheduleGameRow `json:"todays_schedule"`
	TopFreeAgents  TopFreeAgents     `json:"top_free_agents"`
	OnWaivers      []WaiverPlayerRow `json:"on_waivers"`
	PendingClaims  []PendingClaimRow `json:"your_pending_claims"`
	// ResolvedClaims are the agent's claims resolved since its previous
	// turn (loadResolvedClaims).
	ResolvedClaims []ResolvedClaimRow `json:"your_resolved_claims"`
	YourNotes      string             `json:"your_notes"`
	YourAnalysis   DailyAnalysis      `json:"your_analysis"`
}

// BuildDailyPrompt renders the daily context as a compact JSON string.
// Compact (not indented) on purpose: this is the NON-cacheable suffix,
// paid for in tokens on every call. Indented JSON adds ~10% to the
// suffix size with no benefit to the LLM. For human review, pipe the
// log line through `jq`.
func BuildDailyPrompt(input DailyPromptInput) (string, error) {
	b, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("simulation: marshal daily prompt: %w", err)
	}
	return string(b), nil
}

// ============================================================================
// Draft prompt — non-cacheable suffix sent on every draft pick.
// ============================================================================

// DraftInfo is the metadata block at the top of the draft context.
// SnakeDirection is "ascending" on odd rounds (1, 3, 5...) and
// "descending" on even rounds — the agent uses this to predict its
// next pick number.
type DraftInfo struct {
	Round          int    `json:"round"`
	Pick           int    `json:"pick"`
	OverallPick    int    `json:"overall_pick"`
	TotalPicks     int    `json:"total_picks"`
	NextPickIn     int    `json:"next_pick_in"`
	SnakeDirection string `json:"snake_direction"`
}

// DraftRosterRow is the lighter roster view shown during drafting —
// just position/slot/pick, no recent stats (no games have been played).
type DraftRosterRow struct {
	Player   string `json:"player"`
	ID       int64  `json:"id"`
	Position string `json:"position"`
	Slot     string `json:"slot"`
	Pick     int    `json:"pick"`
}

// DraftablePlayer is one row in available_by_position / best_available.
// LastSeason carries the prior-season stats — V1 ranks by prior season
// only to avoid leaking current-season stats into draft decisions
// (wiki puckdb/simulation.md > "Draft").
//
// LastSeason is `any` for the same reason as RosterRow.Last7/Season
// above (heterogeneous skater/goalie rows share one slice); it's
// constructed in draft.go and workflow.go.
type DraftablePlayer struct {
	Player     string `json:"player"`
	ID         int64  `json:"id"`
	Position   string `json:"position"`
	LastSeason any    `json:"last_season"` // SkaterStats or GoalieStats
}

// DraftPromptInput is the full draft-pick context.
//
// AvailableByPosition keys are NHL position codes ("C", "LW", "RW",
// "D", "G"); top 10 per unfilled position. BestAvailableOverall is the
// top 5 BPA regardless of position. Both are pre-sorted by the
// activity, so this struct has no ranking responsibility — it's just a
// transport.
type DraftPromptInput struct {
	DraftInfo            DraftInfo                    `json:"draft_info"`
	YourRoster           []DraftRosterRow             `json:"your_roster"`
	SlotsRemaining       map[string]int               `json:"slots_remaining"`
	AvailableByPosition  map[string][]DraftablePlayer `json:"available_by_position"`
	BestAvailableOverall []DraftablePlayer            `json:"best_available_overall"`
	// Notes carries the agent's persistent scratchpad — sim_agents.notes.
	// Updated via update_notes during the draft (multi-round) and across
	// drafts via the daily phase. The agent sees its own running notes
	// on every draft turn so cross-pick planning works ("locked elite
	// C in round 1, target G in 5-6"). Empty until the agent writes.
	Notes string `json:"notes"`
}

// BuildDraftPrompt renders the draft context as compact JSON. Same
// no-indent rationale as BuildDailyPrompt.
func BuildDraftPrompt(input DraftPromptInput) (string, error) {
	b, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("simulation: marshal draft prompt: %w", err)
	}
	return string(b), nil
}

// ============================================================================
// Free-agent ranking — pure functions, no IO.
// ============================================================================

// MaxTopFreeAgentSkaters / MaxTopFreeAgentGoalies are the
// sizes of the two sub-arrays in `top_free_agents`. The full FA pool
// can be 700+ players mid-season; truncating to these counts keeps the
// daily prompt under control while still showing enough breadth for
// positional planning.
const (
	MaxTopFreeAgentSkaters = 20
	MaxTopFreeAgentGoalies = 5
)

// skaterCompositeScore computes the ranking key for a free-agent
// skater: G + A + PPP over the last_7 window. (wiki puckdb/simulation.md
// > "Daily context"). Other categories (+/-, PIM, SOG) are
// intentionally excluded — they're either neutral (PIM is dual-edged)
// or already correlated with G/A (SOG).
func skaterCompositeScore(s SkaterStats) int {
	return s.G + s.A + s.PPP
}

// RankFreeAgentSkaters returns the top-N skater FAs by composite,
// descending. Ties on recent composite break by season composite
// descending — an empty recent window (first week of the season, a
// league break) scores everyone 0, so this surfaces skaters by their
// season track record instead of the lowest NHL ids — then by ID
// ascending for determinism. RecentScore is set on the returned
// elements; the input slice is not mutated.
//
// topN <= 0 returns an empty slice. topN > len(input) is clamped to
// len(input).
func RankFreeAgentSkaters(candidates []FreeAgentSkaterCandidate, topN int) []FreeAgentSkaterCandidate {
	if topN <= 0 || len(candidates) == 0 {
		return nil
	}
	scored := make([]FreeAgentSkaterCandidate, len(candidates))
	copy(scored, candidates)
	for i := range scored {
		scored[i].RecentScore = skaterCompositeScore(scored[i].Last7)
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].RecentScore != scored[j].RecentScore {
			return scored[i].RecentScore > scored[j].RecentScore
		}
		if si, sj := skaterCompositeScore(scored[i].Season), skaterCompositeScore(scored[j].Season); si != sj {
			return si > sj
		}
		return scored[i].ID < scored[j].ID
	})
	if topN > len(scored) {
		topN = len(scored)
	}
	return scored[:topN]
}

// RankFreeAgentGoalies returns the top-N goalie FAs. A goalie with no
// recent ice time ranks below every goalie who played: a 0-W/0-GA idle
// goalie must not outrank a goalie who started and lost (0 W, positive
// GA) just because his GA is lower. Within each group the order is W
// desc, then lower GA, then season W desc (so two idle goalies break
// by their season track record, not by player id), then ID asc for
// determinism. RecentScore is set to W on the output rows.
func RankFreeAgentGoalies(candidates []FreeAgentGoalieCandidate, topN int) []FreeAgentGoalieCandidate {
	if topN <= 0 || len(candidates) == 0 {
		return nil
	}
	scored := make([]FreeAgentGoalieCandidate, len(candidates))
	copy(scored, candidates)
	for i := range scored {
		scored[i].RecentScore = scored[i].Last7.W
	}
	sort.SliceStable(scored, func(i, j int) bool {
		iPlayed, jPlayed := scored[i].RecentTOI > 0, scored[j].RecentTOI > 0
		if iPlayed != jPlayed {
			return iPlayed
		}
		if scored[i].Last7.W != scored[j].Last7.W {
			return scored[i].Last7.W > scored[j].Last7.W
		}
		// W tie → lower GA wins
		if scored[i].Last7.GA != scored[j].Last7.GA {
			return scored[i].Last7.GA < scored[j].Last7.GA
		}
		// W and GA tie → season W desc, then stable ID order
		if scored[i].Season.W != scored[j].Season.W {
			return scored[i].Season.W > scored[j].Season.W
		}
		return scored[i].ID < scored[j].ID
	})
	if topN > len(scored) {
		topN = len(scored)
	}
	return scored[:topN]
}
