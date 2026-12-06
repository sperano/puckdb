package simulation

import (
	"fmt"
	"time"

	"github.com/sperano/puckdb/internal/llm"
)

// ============================================================================
// Agent — wraps an llm.Client with this agent's pre-built static blocks.
// One Agent per sim_agents row; each owns its own client instance
// configured with the agent's per-call timeout and base URL.
// ============================================================================

// Agent owns everything needed to make a single decision turn for one
// fantasy manager: the LLM client (provider-routed), the cached system
// prompt (built once at construction, byte-stable for the pool's
// lifetime), and the draft + daily tool lists (also byte-stable).
//
// The struct is read-only after NewAgent returns. It can be shared
// across goroutines: each Decide-style call builds its own
// llm.Request from the cached pieces; nothing inside Agent mutates.
//
// ID is the sim_agents.id — the stable identifier used in metrics,
// logs, and error messages. Before PickTeamName completes, this is
// the agent's only name; after, displays prefer Config-side identity
// (none today) or fetch sim_agents.team_name from the DB.
type Agent struct {
	ID     int32
	Config AgentConfig
	Client llm.Client

	systemPrompt string
	draftTools   []llm.Tool
	dailyTools   []llm.Tool

	// autopilotSystemPrompt / autopilotDailyTools replace systemPrompt /
	// dailyTools in a LineupModeAutopilot pool (no set_lineup). Both
	// are byte-stable like their agent-mode counterparts.
	autopilotSystemPrompt string
	autopilotDailyTools   []llm.Tool

	// weeklySystemPrompt replaces autopilotSystemPrompt in a
	// TurnCadenceWeekly pool (always an autopilot pool), in both phases.
	weeklySystemPrompt string

	// researchDraftTools / researchDailyTools /
	// researchAutopilotDailyTools are the tool lists of a pool with
	// research tools: the phase's list followed by the research tools.
	researchDraftTools          []llm.Tool
	researchDailyTools          []llm.Tool
	researchAutopilotDailyTools []llm.Tool

	// loop runs the agent's turns; nil means agentloop.Run over Client
	// (see turnLoop). A claude-code agent has a claudeCodeLoop, a
	// baseline agent a baselineLoop, and neither has a Client.
	loop turnLoop
}

// turnLoop returns what runs the agent's turns: its claude-code or
// baseline loop, or agentloop.Run over Client (read at each turn, so a test may swap it).
func (a *Agent) turnLoop() turnLoop {
	if a.loop != nil {
		return a.loop
	}
	return apiLoop{client: a.Client}
}

// NewAgent builds an Agent from one AgentConfig (one sim_agents row).
//
// providerConfigs is the workspace-wide map of provider → connection
// details (keys, URLs); typically built once via
// llm.NewProviderConfigs(...) and passed in. agent.APIBase, when
// non-empty, OVERRIDES providerConfigs[provider].BaseURL — that's how
// Google Gemini works (provider routing = OpenAI-compatible, but the
// caller supplies a Google base URL).
//
// agent.TimeoutSeconds, when > 0, becomes WithTimeout on the client.
// numTeams is the pool size, baked into the cached system prompt's
// {N} placeholder.
//
// Returns an error if agent.Provider is not a recognized provider
// string, or if the resolved provider has no entry in providerConfigs.
func NewAgent(agentID int32, agent AgentConfig, providerConfigs map[llm.Provider]llm.ProviderConfig, numTeams int) (*Agent, error) {
	if isClaudeCodeProvider(agent.Provider) {
		return newClaudeCodeAgent(agentID, agent, numTeams, ExecClaudeCodeRunner{})
	}
	if isBaselineProvider(agent.Provider) {
		return newBaselineAgent(agentID, agent, numTeams)
	}
	provider, err := resolveProvider(agent.Provider)
	if err != nil {
		return nil, err
	}

	pcfg, ok := providerConfigs[provider]
	if !ok {
		return nil, fmt.Errorf("simulation: no provider config for %s (agent #%d)", provider, agentID)
	}
	if agent.APIBase != "" {
		pcfg.BaseURL = agent.APIBase
	}

	var opts []llm.Option
	if d := agentTimeout(agent); d > 0 {
		opts = append(opts, llm.WithTimeout(d))
	}

	rawClient := llm.NewClientForProvider(provider, pcfg, agent.Model, opts...)
	// Wrap with metrics instrumentation so every Complete call
	// observes puckdb_sim_llm_call_duration_seconds +
	// puckdb_sim_llm_failures_total. Labels are baked in at
	// construction; one wrapper per (pool, agent) lifetime.
	// agentID is the stable identifier (the agent's team_name only
	// exists after Phase 0 PickTeamName completes).
	a := newAgentPrompts(agentID, agent, numTeams)
	a.Client = newInstrumentedLLMClient(rawClient, agent.Provider, agent.Model, agentMetricName(agentID))
	return a, nil
}

// newClaudeCodeAgent builds a claude-code agent whose turns run through
// runner, bounded by the agent's timeout (DefaultClaudeCodeTurnTimeout
// when it sets none). The model must pass ValidateClaudeCodeModel.
func newClaudeCodeAgent(agentID int32, agent AgentConfig, numTeams int, runner ClaudeCodeRunner) (*Agent, error) {
	if err := ValidateClaudeCodeModel(agent.Model); err != nil {
		return nil, fmt.Errorf("simulation: agent #%d: %w", agentID, err)
	}
	timeout := agentTimeout(agent)
	if timeout <= 0 {
		timeout = DefaultClaudeCodeTurnTimeout
	}
	a := newAgentPrompts(agentID, agent, numTeams)
	a.loop = claudeCodeLoop{runner: runner, agentName: agentMetricName(agentID), timeout: timeout}
	return a, nil
}

// agentMetricName is the agent_name label of the agent's metrics.
func agentMetricName(agentID int32) string { return fmt.Sprintf("agent-%d", agentID) }

// newAgentPrompts builds an agent's byte-stable system prompts and tool
// lists, without what runs its turns.
func newAgentPrompts(agentID int32, agent AgentConfig, numTeams int) *Agent {
	return &Agent{
		ID:           agentID,
		Config:       agent,
		systemPrompt: BuildSystemPrompt(agent, numTeams, LineupModeAgent, TurnCadenceDaily),
		draftTools:   DraftTools(),
		dailyTools:   DailyTools(),

		autopilotSystemPrompt: BuildSystemPrompt(agent, numTeams, LineupModeAutopilot, TurnCadenceDaily),
		autopilotDailyTools:   AutopilotDailyTools(),
		weeklySystemPrompt:    BuildSystemPrompt(agent, numTeams, LineupModeAutopilot, TurnCadenceWeekly),

		researchDraftTools:          withResearchTools(DraftTools(), false),
		researchDailyTools:          withResearchTools(DailyTools(), true),
		researchAutopilotDailyTools: withResearchTools(AutopilotDailyTools(), true),
	}
}

// SystemPrompt returns the cached system prompt string. Exposed
// primarily for tests and for cache-hit verification (the prompt must
// stay byte-stable across calls).
func (a *Agent) SystemPrompt() string { return a.systemPrompt }

// DraftTools returns the per-agent tool list for the draft phase.
// Returns the cached slice — callers MUST NOT mutate it.
func (a *Agent) DraftTools() []llm.Tool { return a.draftTools }

// DailyTools returns the per-agent tool list for the daily phase of a
// LineupModeAgent pool. Returns the cached slice — callers MUST NOT
// mutate it.
func (a *Agent) DailyTools() []llm.Tool { return a.dailyTools }

// systemPromptFor returns the system prompt of a pool with config cfg:
// its lineup mode and, in an autopilot pool, its turn cadence (a weekly
// pool is always an autopilot pool), followed by researchRules in a
// pool with research tools. Byte-stable for a given cfg.
func (a *Agent) systemPromptFor(cfg PoolConfig) string {
	prompt := a.autopilotSystemPrompt
	switch {
	case !cfg.Autopilot():
		prompt = a.systemPrompt
	case cfg.Weekly():
		prompt = a.weeklySystemPrompt
	}
	if cfg.ResearchTools {
		return prompt + researchRules
	}
	return prompt
}

// DraftToolsFor returns the cached draft tool list of a pool with config
// cfg: with the research tools (but free_agents) when it has them.
// Callers MUST NOT mutate it.
func (a *Agent) DraftToolsFor(cfg PoolConfig) []llm.Tool {
	if cfg.ResearchTools {
		return a.researchDraftTools
	}
	return a.draftTools
}

// DailyToolsFor returns the cached daily tool list of a pool with config
// cfg: without set_lineup in an autopilot pool, followed by the research
// tools when it has them. Callers MUST NOT mutate it.
func (a *Agent) DailyToolsFor(cfg PoolConfig) []llm.Tool {
	switch {
	case cfg.Autopilot() && cfg.ResearchTools:
		return a.researchAutopilotDailyTools
	case cfg.Autopilot():
		return a.autopilotDailyTools
	case cfg.ResearchTools:
		return a.researchDailyTools
	default:
		return a.dailyTools
	}
}

// DraftMessages assembles the [system, user] message pair for one
// draft pick, with the system prompt of a pool with config cfg. The system message carries Cacheable=true so the
// Anthropic translator places a cache_control marker on it, after the one
// on the trailing cacheable tool (set on agentloop.Config.Tools when
// calling Run): the tools prefix is shared across pools, the system prefix
// per pool.
//
// The returned slice is freshly allocated; callers may extend it.
func (a *Agent) DraftMessages(cfg PoolConfig, input DraftPromptInput) ([]llm.Message, error) {
	user, err := BuildDraftPrompt(input)
	if err != nil {
		return nil, err
	}
	return []llm.Message{
		{Role: "system", Content: a.systemPromptFor(cfg), Cacheable: true},
		{Role: "user", Content: user},
	}, nil
}

// DailyMessages is the daily-management counterpart to DraftMessages.
// Same Cacheable contract.
func (a *Agent) DailyMessages(cfg PoolConfig, input DailyPromptInput) ([]llm.Message, error) {
	user, err := BuildDailyPrompt(input)
	if err != nil {
		return nil, err
	}
	return []llm.Message{
		{Role: "system", Content: a.systemPromptFor(cfg), Cacheable: true},
		{Role: "user", Content: user},
	}, nil
}

// ============================================================================
// Action parsing — convert llm.ToolCall arguments into typed structs.
// ============================================================================

// Action is the parsed form of a tool call. Concrete types are the
// per-tool *Args structs in tools.go (DraftPlayerArgs, SetLineupArgs,
// AddPlayerArgs, ClaimPlayerArgs, DropPlayerArgs, UpdateNotesArgs).
//
// Activities dispatch on the concrete type via type-switch; the
// ToolName() method exists so callers that prefer name-based dispatch
// (e.g., audit logs grouped by tool) don't need to maintain their own
// type → name map.
type Action interface {
	ToolName() string
}

// Marker methods. Compiler enforces every Action implements ToolName().
func (DraftPlayerArgs) ToolName() string { return ToolDraftPlayer }
func (SetLineupArgs) ToolName() string   { return ToolSetLineup }
func (AddPlayerArgs) ToolName() string   { return ToolAddPlayer }
func (ClaimPlayerArgs) ToolName() string { return ToolClaimPlayer }
func (DropPlayerArgs) ToolName() string  { return ToolDropPlayer }
func (UpdateNotesArgs) ToolName() string { return ToolUpdateNotes }
func (SetTeamNameArgs) ToolName() string { return ToolSetTeamName }

// ParseAction converts an llm.ToolCall into the right typed Action.
// Returns an error for unknown tool names — RecoverAction (recovery.go)
// layers fuzzy recovery on top; the activities record the call as a
// parse-error tool call rather than crash. The returned error is also
// suitable to surface back to the LLM as a tool result so the model
// can correct itself in the next round.
func ParseAction(call llm.ToolCall) (Action, error) {
	switch call.Function.Name {
	case ToolDraftPlayer:
		args, err := ParseArgs[DraftPlayerArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolSetLineup:
		args, err := ParseArgs[SetLineupArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolAddPlayer:
		args, err := ParseArgs[AddPlayerArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolClaimPlayer:
		args, err := ParseArgs[ClaimPlayerArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolDropPlayer:
		args, err := ParseArgs[DropPlayerArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolUpdateNotes:
		args, err := ParseArgs[UpdateNotesArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	case ToolSetTeamName:
		args, err := ParseArgs[SetTeamNameArgs](call)
		if err != nil {
			return nil, err
		}
		return args, nil
	default:
		if act, ok, err := parseResearchAction(call, strictResearchArgs); ok {
			return act, err
		}
		return nil, fmt.Errorf("simulation: unknown tool %q", call.Function.Name)
	}
}

// ============================================================================
// Provider string parsing — keeps AgentConfig YAML-friendly.
// ============================================================================

// agentTimeout returns the per-agent HTTP timeout derived from
// AgentConfig.TimeoutSeconds, or zero if no override is configured.
// Zero means "use llm.defaultHTTPTimeout" — NewAgent skips the
// WithTimeout option in that case.
func agentTimeout(agent AgentConfig) time.Duration {
	if agent.TimeoutSeconds <= 0 {
		return 0
	}
	return time.Duration(agent.TimeoutSeconds) * time.Second
}

// resolveProvider turns AgentConfig.Provider (a free-form string from
// YAML config) into the llm.Provider enum.
//
// The simulation accepts llm.ParseProvider's names plus Google's:
// "google" (and its "gemini" alias, the same canonicalization pricing
// uses) routes to ProviderOpenAI because Gemini is reachable through an
// OpenAI-compatible endpoint. The
// caller MUST set agent.APIBase to the Gemini URL — there is no global
// Gemini base in llm.NewProviderConfigs. The alias stays here, not in
// llm.ParseProvider: the other ParseProvider callers (news extraction)
// have no per-agent base URL to point a Gemini request at.
func resolveProvider(s string) (llm.Provider, error) {
	switch canonicalProviderName(s) {
	case "":
		return 0, fmt.Errorf("simulation: agent provider is required")
	case PricingProviderGoogle:
		return llm.ProviderOpenAI, nil
	}
	provider, err := llm.ParseProvider(s)
	if err != nil {
		return 0, fmt.Errorf("simulation: unknown provider %q (expected anthropic, openai, ollama, google, %s, %s)", s, ProviderClaudeCode, ProviderBaseline)
	}
	return provider, nil
}
