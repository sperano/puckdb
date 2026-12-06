package documentaryview

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTurningPointRulesRejectUnsupportedScoringType(t *testing.T) {
	_, err := turningPointRules("point", nil)
	require.ErrorIs(t, err, ErrUnsupportedRules)
	assert.Equal(t, `documentary turning points do not support the league rules: scoring type "point"`, err.Error())
}

func TestTurningPointRulesRejectUnsupportedCategory(t *testing.T) {
	_, err := turningPointRules("roto", []sqlcdb.YahooLeagueStatCategory{
		{StatID: 9999, Enabled: true, Abbr: "Mystery", SortOrder: pgtype.Int2{Int16: 1, Valid: true}},
	})
	require.ErrorIs(t, err, ErrUnsupportedRules)
	assert.Contains(t, err.Error(), "categories [Mystery]")
}
