package workflow

import "go.temporal.io/sdk/workflow"

const WorkflowIDFetchYahooPlayers = "fetch-yahoo-players"

// GroupFetchYahooPlayers is the only progress group of
// FetchYahooPlayersWorkflow.
const GroupFetchYahooPlayers = 0

// FetchYahooPlayersInput is the workflow's input; game list downloads do
// not use it.
type FetchYahooPlayersInput struct{}

// FetchYahooPlayersWorkflow downloads the game player list of each NHL
// season whose list is due (see fetchYahooGamePlayerLists).
func FetchYahooPlayersWorkflow(ctx workflow.Context, _ *FetchYahooPlayersInput) error {
	return fetchYahooGamePlayerLists(ctx)
}
