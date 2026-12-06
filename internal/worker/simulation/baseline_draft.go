package simulation

import (
	"context"
	"fmt"
	"maps"
)

// baselineDraftTurn makes one draft pick with draft_player. Every policy
// reads only the pick's input: the prior-season rankings the workflow
// built (SkaterDraftCandidate, GoalieDraftCandidate), the players taken
// and the agent's remaining starter need. A pick the executor refuses
// leaves the turn without one, and DraftPick's fallback picks instead.
func baselineDraftTurn(ctx context.Context, turn *baselineTurn, policy BaselinePolicy, in DraftPickInput) string {
	playerID := BaselineDraftPick(policy, in)
	if playerID == 0 {
		return fmt.Sprintf("baseline %s: no player to draft", policy)
	}
	turn.call(ctx, ToolDraftPlayer, DraftPlayerArgs{
		PlayerID: playerID,
		Reason:   baselineDraftReason(policy),
	})
	return fmt.Sprintf("baseline %s: drafted player %d", policy, playerID)
}

// BaselineDraftPick returns the player a policy drafts with this input, 0
// when none is available to it:
//
//   - best-available and streamer: the best-ranked available player at
//     the position of greatest remaining starter need (FallbackDraftPick).
//   - punt-goalies: the same over skaters only: no goalie need and no
//     goalie candidate, so it never drafts a goalie.
func BaselineDraftPick(policy BaselinePolicy, in DraftPickInput) int64 {
	taken := setOf(in.Taken)
	need := in.DraftPrompt.SlotsRemaining
	goalies := in.RankedGoalies
	if policy == BaselinePuntGoalies {
		need = withoutGoalieNeed(need)
		goalies = nil
	}
	return FallbackDraftPick(need, in.RankedSkaters, goalies, taken)
}

// withoutGoalieNeed copies need with no remaining goalie slot.
func withoutGoalieNeed(need map[string]int) map[string]int {
	out := maps.Clone(need)
	delete(out, string(SlotG))
	return out
}

// baselineDraftReason is the reasoning recorded with a policy's pick.
func baselineDraftReason(policy BaselinePolicy) string {
	if policy == BaselinePuntGoalies {
		return "baseline punt-goalies: best prior-season skater at the position of greatest skater need"
	}
	return fmt.Sprintf("baseline %s: best prior-season player at the position of greatest starter need", policy)
}
