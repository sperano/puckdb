package llm

import (
	"errors"
	"fmt"
)

// Anthropic effort levels (output_config.effort): how much a model with
// adaptive thinking thinks and spends on a response.
const (
	EffortLow    = "low"
	EffortMedium = "medium"
	EffortHigh   = "high"
	EffortXHigh  = "xhigh"
	EffortMax    = "max"
)

// ErrInvalidEffort reports an effort that is not one of the Effort* levels.
var ErrInvalidEffort = errors.New("invalid effort")

// ParseEffort checks an Anthropic effort level: one of the Effort* constants,
// or empty for the model's default (no thinking or effort setting sent).
func ParseEffort(s string) (string, error) {
	switch s {
	case "", EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		return s, nil
	}
	return "", fmt.Errorf("%w %q: want %s, %s, %s, %s, %s or empty", ErrInvalidEffort, s,
		EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax)
}
