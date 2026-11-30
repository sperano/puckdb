package simulation

import (
	"context"
	"errors"

	"github.com/sperano/puckdb/internal/sqlcdb"
)

// researchQueriesFake returns scripted rows and records every call's
// parameters, so a test can tell that a rejected call reached no query.
type researchQueriesFake struct {
	players       []sqlcdb.Player
	nameMatches   int32
	search        []sqlcdb.SearchSimResearchPlayersRow
	skaterLog     []sqlcdb.ListSimResearchSkaterGameLogRow
	skaterTotals  []sqlcdb.ListSimResearchSkaterTotalsRow
	goalieTotals  []sqlcdb.ListSimResearchGoalieTotalsRow
	skaterSeasons []sqlcdb.ListSimResearchSkaterSeasonsRow
	pastGames     []sqlcdb.ListSimResearchTeamPastGamesRow
	upcoming      []sqlcdb.ListSimResearchTeamUpcomingGamesRow
	standings     []sqlcdb.ListSimResearchStandingsRow
	abbrevs       []sqlcdb.ListSimResearchTeamAbbrevsRow
	err           error

	calls        []string
	countParams  []sqlcdb.CountSimResearchPlayerNameMatchesParams
	searchParams []sqlcdb.SearchSimResearchPlayersParams
	totalsParams []sqlcdb.ListSimResearchSkaterTotalsParams
	seasonParams []sqlcdb.ListSimResearchSkaterSeasonsParams
	logParams    []sqlcdb.ListSimResearchSkaterGameLogParams
}

var _ researchQueries = (*researchQueriesFake)(nil)

func (f *researchQueriesFake) record(name string) error {
	f.calls = append(f.calls, name)
	return f.err
}

func (f *researchQueriesFake) CountSimResearchPlayerNameMatches(_ context.Context, arg sqlcdb.CountSimResearchPlayerNameMatchesParams) (int32, error) {
	f.countParams = append(f.countParams, arg)
	return f.nameMatches, f.record("count_name_matches")
}

func (f *researchQueriesFake) SearchSimResearchPlayers(_ context.Context, arg sqlcdb.SearchSimResearchPlayersParams) ([]sqlcdb.SearchSimResearchPlayersRow, error) {
	f.searchParams = append(f.searchParams, arg)
	return f.search, f.record("search")
}

func (f *researchQueriesFake) ListSimResearchSkaterGameLog(_ context.Context, arg sqlcdb.ListSimResearchSkaterGameLogParams) ([]sqlcdb.ListSimResearchSkaterGameLogRow, error) {
	f.logParams = append(f.logParams, arg)
	return f.skaterLog, f.record("skater_log")
}

func (f *researchQueriesFake) ListSimResearchGoalieGameLog(context.Context, sqlcdb.ListSimResearchGoalieGameLogParams) ([]sqlcdb.ListSimResearchGoalieGameLogRow, error) {
	return nil, f.record("goalie_log")
}

func (f *researchQueriesFake) ListSimResearchSkaterTotals(_ context.Context, arg sqlcdb.ListSimResearchSkaterTotalsParams) ([]sqlcdb.ListSimResearchSkaterTotalsRow, error) {
	f.totalsParams = append(f.totalsParams, arg)
	return f.skaterTotals, f.record("skater_totals")
}

func (f *researchQueriesFake) ListSimResearchGoalieTotals(context.Context, sqlcdb.ListSimResearchGoalieTotalsParams) ([]sqlcdb.ListSimResearchGoalieTotalsRow, error) {
	return f.goalieTotals, f.record("goalie_totals")
}

func (f *researchQueriesFake) ListSimResearchSkaterSeasons(_ context.Context, arg sqlcdb.ListSimResearchSkaterSeasonsParams) ([]sqlcdb.ListSimResearchSkaterSeasonsRow, error) {
	f.seasonParams = append(f.seasonParams, arg)
	return f.skaterSeasons, f.record("skater_seasons")
}

func (f *researchQueriesFake) ListSimResearchGoalieSeasons(context.Context, sqlcdb.ListSimResearchGoalieSeasonsParams) ([]sqlcdb.ListSimResearchGoalieSeasonsRow, error) {
	return nil, f.record("goalie_seasons")
}

func (f *researchQueriesFake) ListSimResearchTeamPastGames(context.Context, sqlcdb.ListSimResearchTeamPastGamesParams) ([]sqlcdb.ListSimResearchTeamPastGamesRow, error) {
	return f.pastGames, f.record("past_games")
}

func (f *researchQueriesFake) ListSimResearchTeamUpcomingGames(context.Context, sqlcdb.ListSimResearchTeamUpcomingGamesParams) ([]sqlcdb.ListSimResearchTeamUpcomingGamesRow, error) {
	return f.upcoming, f.record("upcoming_games")
}

func (f *researchQueriesFake) ListSimResearchStandings(context.Context, sqlcdb.ListSimResearchStandingsParams) ([]sqlcdb.ListSimResearchStandingsRow, error) {
	return f.standings, f.record("standings")
}

func (f *researchQueriesFake) ListSimResearchTeamAbbrevs(context.Context, int32) ([]sqlcdb.ListSimResearchTeamAbbrevsRow, error) {
	return f.abbrevs, f.record("abbrevs")
}

func (f *researchQueriesFake) GetPlayersByIDs(_ context.Context, ids []int64) ([]sqlcdb.Player, error) {
	if err := f.record("players"); err != nil {
		return nil, err
	}
	want := make(map[int64]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	var out []sqlcdb.Player
	for _, p := range f.players {
		if want[p.ID] {
			out = append(out, p)
		}
	}
	return out, nil
}

// errResearchDown is a research query failure.
var errResearchDown = errors.New("research db down")

// researchPlayer is a players row with a position.
func researchPlayer(id int64, first, last string, pos sqlcdb.PlayerPosition) sqlcdb.Player {
	return sqlcdb.Player{
		ID: id, FirstName: first, LastName: last,
		Position: sqlcdb.NullPlayerPosition{PlayerPosition: pos, Valid: true},
	}
}
