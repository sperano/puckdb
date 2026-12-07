package yahoo

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/sperano/puckdb/internal/cache"
	"github.com/sperano/puckdb/internal/resource"
	"github.com/sperano/puckdb/internal/sqlcdb"
	"github.com/sperano/puckdb/internal/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestMatchupWeekDates(t *testing.T) {
	day := func(s string) pgtype.Date {
		d, err := time.Parse(time.DateOnly, s)
		require.NoError(t, err)
		return pgtype.Date{Time: d, Valid: true}
	}
	tests := []struct {
		name       string
		start, end string
		want       [2]pgtype.Date
	}{
		{"monday to sunday", "2026-11-30", "2026-12-06", [2]pgtype.Date{day("2026-11-30"), day("2026-12-06")}},
		{"one day", "2026-12-07", "2026-12-07", [2]pgtype.Date{day("2026-12-07"), day("2026-12-07")}},
		{"absent", "", "", [2]pgtype.Date{}},
		{"start only", "2026-11-30", "", [2]pgtype.Date{}},
		{"malformed end", "2026-11-30", "2026-02-30", [2]pgtype.Date{}},
		{"reversed", "2026-12-06", "2026-11-30", [2]pgtype.Date{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end := matchupWeekDates(store.Matchup{WeekStart: tt.start, WeekEnd: tt.end})
			assert.Equal(t, tt.want, [2]pgtype.Date{start, end})
		})
	}
}

func TestImportYahooMatchupsStoresWeekDates(t *testing.T) {
	const xml = `<?xml version="1.0" encoding="UTF-8"?>
<fantasy_content><league><scoreboard><week>9</week><matchups count="1"><matchup>
  <week>9</week><week_start>2026-11-30</week_start><week_end>2026-12-06</week_end>
  <status>midevent</status><is_playoffs>0</is_playoffs><is_consolation>0</is_consolation>
  <teams count="2">
    <team><team_id>3</team_id><team_points><total>4</total></team_points></team>
    <team><team_id>7</team_id><team_points><total>5</total></team_points></team>
  </teams>
</matchup></matchups></scoreboard></league></fantasy_content>`
	mem := store.NewMemStorage()
	res := resource.Matchups{Season: 2026, LeagueID: 5, Week: 9}
	require.NoError(t, mem.Write(context.Background(), res.Path(), []byte(xml)))
	q := &MockQueries{}
	var stored []sqlcdb.UpsertYahooMatchupBatchParams
	q.On("UpsertYahooMatchupBatch", mock.Anything, mock.Anything).
		Run(func(args mock.Arguments) { stored = args.Get(1).([]sqlcdb.UpsertYahooMatchupBatchParams) }).
		Return(sqlcdb.NewUpsertYahooMatchupBatchBatchResults(&mockBatchResults{}, 1))
	a := &ImportActivities{Storage: mem, GobCache: cache.NewGobCache(nil), Queries: q}

	imported, err := a.importYahooMatchups(context.Background(), ImportYahooLeagueDataInput{Season: 2026, LeagueID: 5})

	require.NoError(t, err)
	assert.Equal(t, 1, imported)
	require.Len(t, stored, 1)
	assert.Equal(t, "2026-11-30", stored[0].WeekStart.Time.Format(time.DateOnly))
	assert.Equal(t, "2026-12-06", stored[0].WeekEnd.Time.Format(time.DateOnly))
	assert.True(t, stored[0].WeekStart.Valid)
	assert.True(t, stored[0].WeekEnd.Valid)
}
