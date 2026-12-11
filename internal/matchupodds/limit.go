package matchupodds

import "context"

// MaxConcurrentScenarioRuns bounds the scenario comparisons a Limited runs
// at once: each forecasts the week, seconds of CPU.
const MaxConcurrentScenarioRuns = 2

// Limited runs a Service's scenario comparisons at most
// MaxConcurrentScenarioRuns at once; a further one waits for a slot or its
// context.
type Limited struct {
	Service Service
	slots   chan struct{}
}

// NewLimited bounds s's concurrent scenario comparisons.
func NewLimited(s Service) *Limited {
	return &Limited{Service: s, slots: make(chan struct{}, MaxConcurrentScenarioRuns)}
}

// Scenarios runs Service.Scenarios once a slot is free.
func (l *Limited) Scenarios(ctx context.Context, req ScenarioRequest) (ScenarioReport, error) {
	select {
	case l.slots <- struct{}{}:
		defer func() { <-l.slots }()
	case <-ctx.Done():
		return ScenarioReport{}, ctx.Err()
	}
	return l.Service.Scenarios(ctx, req)
}
