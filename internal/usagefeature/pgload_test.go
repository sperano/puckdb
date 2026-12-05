package usagefeature

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

func TestLogCoverage(t *testing.T) {
	for name, tc := range map[string]struct {
		period             sqlcdb.PeriodType
		gwg, ppGoals, ppPt int
		want               LogCoverage
	}{
		"regulation with its game-winner":         {sqlcdb.PeriodTypeREG, 1, 2, 3, LogsImported},
		"overtime with its game-winner":           {sqlcdb.PeriodTypeOT, 1, 0, 0, LogsImported},
		"regulation without a game-winner":        {sqlcdb.PeriodTypeREG, 0, 0, 0, LogsMissing},
		"overtime without a game-winner":          {sqlcdb.PeriodTypeOT, 0, 1, 2, LogsMissing},
		"shootout":                                {sqlcdb.PeriodTypeSO, 0, 1, 2, LogsUnverifiable},
		"shootout with power-play goal lost":      {sqlcdb.PeriodTypeSO, 0, 1, 0, LogsMissing},
		"game-winner but power-play points short": {sqlcdb.PeriodTypeREG, 1, 2, 1, LogsMissing},
	} {
		assert.Equal(t, tc.want, logCoverage(tc.period, tc.gwg, tc.ppGoals, tc.ppPt), name)
	}
}
