package simulation

import "fmt"

// researchRules follows the system prompt of a pool with research tools
// (wiki puckdb/simulation.md > "Research tools"); a pool without them has
// none, so its prompt is unchanged.
var researchRules = fmt.Sprintf(`

Research tools (search_player, player_game_log, player_stats_to_date, team_schedule,
standings_as_of, prior_season_stats, and free_agents in daily turns) are read-only: they
change nothing and are not actions, so they need no reason. They only see games played
before today: today's games and everything after are hidden, apart from the dates and
opponents of upcoming games. You may make at most %d research calls per turn; they do not
use up the rounds in which you act. Research only what can change a decision.`, MaxResearchCallsPerTurn)

// weeklyTurnRules is the {turn_rules} block of a TurnCadenceWeekly pool's
// system prompt (wiki puckdb/simulation.md > "Turn cadence"). A weekly
// pool is always an autopilot pool, so it follows autopilotLineupRules.
const weeklyTurnRules = `

Turns are weekly: you get a turn on the pool's first day and then every 7 days, not
every day; next_turn in the context is the date of your next one (absent at your last
turn). Between turns everything else still runs every day: waiver claims resolve on their
resolves_on date, the lineup is set automatically, and every game counts. A claim you file
now resolves on its date; you see the outcome in your_resolved_claims at your first turn
on or after that date, so a claim resolving after your last turn is never shown. In the context,
games_next_7_days counts each player's games from today until your next turn, and last_7
covers the 7 days since your last turn.`

// ResolvedClaimRow is one of the agent's waiver claims resolved since
// its previous turn: won (the player joined the roster, the drop player
// left it), lost (a higher-priority claim won) or cancelled (the player
// went to another team). Shown so an agent whose claim resolved between
// two turns learns the outcome at the next one.
type ResolvedClaimRow struct {
	Player     string `json:"player"`
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	ResolvedOn string `json:"resolved_on"`
	DropPlayer string `json:"drop_player,omitempty"`
}
