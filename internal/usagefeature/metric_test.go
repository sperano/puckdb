package usagefeature

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestCoverageStatus(t *testing.T) {
	for _, tc := range []struct {
		covered, games int
		want           Status
	}{
		{5, 5, StatusOK},
		{4, 5, StatusPartial},
		{3, 5, StatusMissing},
		{8, 10, StatusPartial},
		{7, 10, StatusMissing},
		{0, 1, StatusMissing},
		{0, 0, StatusMissing},
	} {
		assert.Equal(t, tc.want, coverageStatus(tc.covered, tc.games), "%d of %d", tc.covered, tc.games)
	}
}

func TestStatusReadable(t *testing.T) {
	assert.True(t, StatusOK.Readable())
	assert.True(t, StatusPartial.Readable())
	assert.False(t, StatusMissing.Readable())
	assert.False(t, StatusNotApplicable.Readable())
}
