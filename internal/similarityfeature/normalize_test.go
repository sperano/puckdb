package similarityfeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSummarizeIdenticalNonDyadicValuesIsConstant(t *testing.T) {
	got := summarize([]float64{0.1, 0.1, 0.1})
	assert.Equal(t, 3, got.count)
	assert.Equal(t, float64(0), got.stddev)
}
