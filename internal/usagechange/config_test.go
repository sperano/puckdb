package usagechange

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigValidate_DefaultIsValid(t *testing.T) {
	require.NoError(t, DefaultConfig().Validate())
}

func TestConfigValidate_ReportsEveryBadField(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"min recent below two", func(c *Config) { c.MinRecentGames = 1 }, "min recent games 1 must be in [2, recent games 15]"},
		{"min recent above recent", func(c *Config) { c.MinRecentGames = 16 }, "min recent games 16 must be in [2, recent games 15]"},
		{"min baseline below two", func(c *Config) { c.MinBaselineGames = 1 }, "min baseline games 1 must be in [2, baseline games 30]"},
		{"min baseline above baseline", func(c *Config) { c.BaselineGames = 9 }, "min baseline games 10 must be in [2, baseline games 9]"},
		{"absence", func(c *Config) { c.AbsenceGames = 0 }, "absence games 0 must be at least 1"},
		{"min z", func(c *Config) { c.MinZ = -1 }, "min z -1 must be positive and finite"},
		{"min z NaN", func(c *Config) { c.MinZ = math.NaN() }, "min z NaN must be positive and finite"},
		{"min z infinite", func(c *Config) { c.MinZ = math.Inf(1) }, "min z +Inf must be positive and finite"},
		{"sustained NaN", func(c *Config) { c.SustainedShare = math.NaN() }, "sustained share NaN must be in (0, 1]"},
		{"sustained zero", func(c *Config) { c.SustainedShare = 0 }, "sustained share 0 must be in (0, 1]"},
		{"sustained above one", func(c *Config) { c.SustainedShare = 1.5 }, "sustained share 1.5 must be in (0, 1]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			tc.mutate(&c)
			assert.EqualError(t, c.Validate(), tc.want)
		})
	}
}

func TestConfigValidate_JoinsErrors(t *testing.T) {
	c := DefaultConfig()
	c.AbsenceGames, c.MinZ = 0, 0
	assert.EqualError(t, c.Validate(), "absence games 0 must be at least 1\nmin z 0 must be positive and finite")
}

func TestConfigValidate_AcceptsTheExactLimits(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*Config)
	}{
		{"min recent two", func(c *Config) { c.MinRecentGames = 2 }},
		{"min recent equals recent", func(c *Config) { c.MinRecentGames = c.RecentGames }},
		{"min baseline two", func(c *Config) { c.MinBaselineGames = 2 }},
		{"min baseline equals baseline", func(c *Config) { c.MinBaselineGames = c.BaselineGames }},
		{"absence one", func(c *Config) { c.AbsenceGames = 1 }},
		{"sustained one", func(c *Config) { c.SustainedShare = 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := DefaultConfig()
			tc.mutate(&c)
			assert.NoError(t, c.Validate())
		})
	}
}
