package forecast

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestDefaultConfigValidates(t *testing.T) {
	require.NoError(t, DefaultConfig().Validate())
}

func TestDefaultConfigValues(t *testing.T) {
	c := DefaultConfig()
	require.Equal(t, 1000, c.Draws)
	require.Equal(t, uint64(1), c.Seed)
	require.Equal(t, 20.0, c.RatePriorGames)
	require.Equal(t, 5.0, c.CohortPriorGames)
	require.Equal(t, 2.0, c.AvailabilityPriorGames)
	require.Equal(t, 4.0, c.AvailabilityHalfLifeGames)
	require.Equal(t, 300.0, c.ShootingPriorShots)
	require.Equal(t, 1000.0, c.SavePriorShots)
	require.Equal(t, 200.0, c.FaceoffPriorDraws)
	require.Equal(t, 50.0, c.PowerPlayPriorPoints)
	require.Equal(t, 60.0, c.TeamGameShape)
	require.Equal(t, 25.0, c.PlayerGameShape)
	require.Equal(t, 0.8, c.PlusMinusEventsPerGame)
	require.Equal(t, 3.0, c.LeagueGoalsPerGame)
	require.Equal(t, 10, c.SparseGames)
}

func TestConfigValidateRejects(t *testing.T) {
	nan, inf := math.NaN(), math.Inf(1)
	tests := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"draws zero", func(c *Config) { c.Draws = 0 }, "draws must be in [1, 20000], got 0"},
		{"draws negative", func(c *Config) { c.Draws = -1 }, "draws must be in [1, 20000], got -1"},
		{"draws above max", func(c *Config) { c.Draws = MaxDraws + 1 }, "got 20001"},
		{"sparse games negative", func(c *Config) { c.SparseGames = -1 }, "sparse games must not be negative"},
		{"rate prior zero", func(c *Config) { c.RatePriorGames = 0 }, "rate prior games must be positive"},
		{"rate prior NaN", func(c *Config) { c.RatePriorGames = nan }, "rate prior games must be positive"},
		{"rate prior inf", func(c *Config) { c.RatePriorGames = inf }, "rate prior games must be positive"},
		{"cohort prior zero", func(c *Config) { c.CohortPriorGames = 0 }, "cohort prior games must be positive"},
		{"cohort prior NaN", func(c *Config) { c.CohortPriorGames = nan }, "cohort prior games must be positive"},
		{"availability prior zero", func(c *Config) { c.AvailabilityPriorGames = 0 }, "availability prior games must be positive"},
		{"availability prior inf", func(c *Config) { c.AvailabilityPriorGames = inf }, "availability prior games must be positive"},
		{"half-life zero", func(c *Config) { c.AvailabilityHalfLifeGames = 0 }, "availability half-life must be positive"},
		{"half-life NaN", func(c *Config) { c.AvailabilityHalfLifeGames = nan }, "availability half-life must be positive"},
		{"shooting prior zero", func(c *Config) { c.ShootingPriorShots = 0 }, "shooting prior shots must be positive"},
		{"shooting prior inf", func(c *Config) { c.ShootingPriorShots = inf }, "shooting prior shots must be positive"},
		{"save prior zero", func(c *Config) { c.SavePriorShots = 0 }, "save prior shots must be positive"},
		{"save prior NaN", func(c *Config) { c.SavePriorShots = nan }, "save prior shots must be positive"},
		{"faceoff prior zero", func(c *Config) { c.FaceoffPriorDraws = 0 }, "faceoff prior draws must be positive"},
		{"faceoff prior inf", func(c *Config) { c.FaceoffPriorDraws = inf }, "faceoff prior draws must be positive"},
		{"power-play prior zero", func(c *Config) { c.PowerPlayPriorPoints = 0 }, "power-play prior points must be positive"},
		{"power-play prior NaN", func(c *Config) { c.PowerPlayPriorPoints = nan }, "power-play prior points must be positive"},
		{"league goals zero", func(c *Config) { c.LeagueGoalsPerGame = 0 }, "league goals per game must be positive"},
		{"league goals inf", func(c *Config) { c.LeagueGoalsPerGame = inf }, "league goals per game must be positive"},
		{"team shape negative", func(c *Config) { c.TeamGameShape = -1 }, "team game shape must be non-negative"},
		{"team shape NaN", func(c *Config) { c.TeamGameShape = nan }, "team game shape must be non-negative"},
		{"team shape inf", func(c *Config) { c.TeamGameShape = inf }, "team game shape must be non-negative"},
		{"player shape negative", func(c *Config) { c.PlayerGameShape = -1 }, "player game shape must be non-negative"},
		{"player shape NaN", func(c *Config) { c.PlayerGameShape = nan }, "player game shape must be non-negative"},
		{"plus-minus events negative", func(c *Config) { c.PlusMinusEventsPerGame = -0.1 }, "plus-minus events per game must be non-negative"},
		{"plus-minus events inf", func(c *Config) { c.PlusMinusEventsPerGame = inf }, "plus-minus events per game must be non-negative"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := DefaultConfig()
			tt.mutate(&c)
			require.ErrorContains(t, c.Validate(), tt.want)
		})
	}
}

func TestConfigValidateAcceptsBoundaries(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Config)
	}{
		{"one draw", func(c *Config) { c.Draws = 1 }},
		{"max draws", func(c *Config) { c.Draws = MaxDraws }},
		{"zero sparse games", func(c *Config) { c.SparseGames = 0 }},
		{"shared factors off", func(c *Config) { c.TeamGameShape, c.PlayerGameShape = 0, 0 }},
		{"no plus-minus events", func(c *Config) { c.PlusMinusEventsPerGame = 0 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := DefaultConfig()
			tt.mutate(&c)
			require.NoError(t, c.Validate())
		})
	}
}
