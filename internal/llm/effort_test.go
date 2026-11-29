package llm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseEffort_AcceptsEveryLevelAndEmpty(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"", "low", "medium", "high", "xhigh", "max"} {
		got, err := ParseEffort(s)
		require.NoError(t, err, s)
		assert.Equal(t, s, got)
	}
}

func TestParseEffort_RejectsOtherValues(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"none", "minimal", "High", " low"} {
		_, err := ParseEffort(s)
		require.ErrorIs(t, err, ErrInvalidEffort, s)
	}
	_, err := ParseEffort("none")
	assert.EqualError(t, err, `invalid effort "none": want low, medium, high, xhigh, max or empty`)
}
