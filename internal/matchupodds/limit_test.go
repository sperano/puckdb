package matchupodds

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLimitedWaitsForASlotOrItsContext(t *testing.T) {
	l := NewLimited(Service{})
	for range MaxConcurrentScenarioRuns {
		l.slots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := l.Scenarios(ctx, scenarioRequest(Scenario{Bench: []LineupChange{{YahooPlayerID: 1}}}))

	require.ErrorIs(t, err, context.Canceled, "every slot is taken")
}

func TestLimitedRunsTheServiceAndFreesItsSlot(t *testing.T) {
	l := NewLimited(Service{})

	_, err := l.Scenarios(context.Background(), scenarioRequest(Scenario{Name: "empty"}))

	require.ErrorIs(t, err, ErrInvalidRequest, "the service ran")
	require.Empty(t, l.slots, "the slot is free again")
}
