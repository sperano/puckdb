package simulation

import (
	"context"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"github.com/sperano/puckdb/internal/matching"
	"github.com/sperano/puckdb/internal/pgconv"
	"github.com/sperano/puckdb/internal/sqlcdb"
)

// seasonIDStep is the difference between two consecutive season IDs
// (20232024 → 20242025).
const seasonIDStep = 10001

// Rounding of the derived goalie rates.
const (
	gaaDecimals   = 2
	svPctDecimals = 3
)

// researchSkaterLine is a skater's totals over some games.
type researchSkaterLine struct {
	GP         int32  `json:"gp"`
	G          int32  `json:"g"`
	A          int32  `json:"a"`
	PTS        int32  `json:"pts"`
	PlusMinus  int32  `json:"plus_minus"`
	PIM        int32  `json:"pim"`
	PPP        int32  `json:"ppp"`
	SOG        int32  `json:"sog"`
	TOIPerGame string `json:"toi_per_game"`
}

// researchGoalieLine is a goalie's totals over some games.
type researchGoalieLine struct {
	GP    int32   `json:"gp"`
	W     int32   `json:"w"`
	L     int32   `json:"l"`
	OTL   int32   `json:"otl"`
	GA    int32   `json:"ga"`
	GAA   float64 `json:"gaa"`
	SVPct float64 `json:"sv_pct"`
}

func newResearchGoalieLine(gp, w, l, otl, ga, shots, saves int32, toi int64) researchGoalieLine {
	return researchGoalieLine{
		GP: gp, W: w, L: l, OTL: otl, GA: ga,
		GAA:   roundTo(goalsAgainstAverage(int(ga), int(toi)), gaaDecimals),
		SVPct: roundTo(savePct(saves, shots), svPctDecimals),
	}
}

// savePct is saves over shots, 0 without a shot.
func savePct(saves, shots int32) float64 {
	if shots <= 0 {
		return 0
	}
	return float64(saves) / float64(shots)
}

func roundTo(v float64, decimals int) float64 {
	scale := math.Pow10(decimals)
	return math.Round(v*scale) / scale
}

// playerName is the display name of a player row.
func playerName(p sqlcdb.Player) string { return p.FirstName + " " + p.LastName }

// ----------------------------------------------------------------------------
// search_player
// ----------------------------------------------------------------------------

type researchPlayerRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position string `json:"position"`
	TeamID   int64  `json:"team_id"`
	Team     string `json:"team,omitempty"`
	LastGame string `json:"last_game"`
	Status   string `json:"status,omitempty"`
}

func (r researcher) searchPlayer(ctx context.Context, a SearchPlayerArgs) (string, error) {
	name := strings.TrimSpace(a.Name)
	if n := utf8.RuneCountInString(name); n < minSearchNameRunes || n > maxSearchNameRunes {
		return "", argErrorf("name must be %d to %d characters (got %d)", minSearchNameRunes, maxSearchNameRunes, n)
	}
	limit, err := boundedInt("limit", a.Limit, defaultSearchRows, 1, maxSearchRows)
	if err != nil {
		return "", err
	}
	pattern := "%" + escapeLike(matching.NormalizeName(name)) + "%"
	matches, err := r.q.CountSimResearchPlayerNameMatches(ctx, sqlcdb.CountSimResearchPlayerNameMatchesParams{
		Pattern: pattern, BeforeDate: r.asOf,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research count name matches: %w", err)
	}
	if matches > searchMaxNameMatches {
		return "", argErrorf("name %q matches %d players, more than %d: give more of the name", name, matches, searchMaxNameMatches)
	}
	rows, err := r.q.SearchSimResearchPlayers(ctx, sqlcdb.SearchSimResearchPlayersParams{
		Pattern:    pattern,
		BeforeDate: r.asOf,
		MaxRows:    limit,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research search players: %w", err)
	}
	abbrevs, err := r.teamAbbrevs(ctx)
	if err != nil {
		return "", err
	}
	out := make([]researchPlayerRow, 0, len(rows))
	for _, row := range rows {
		out = append(out, researchPlayerRow{
			ID: row.PlayerID, Name: row.FirstName + " " + row.LastName,
			Position: pgconv.FormatPlayerPosition(row.Position),
			TeamID:   row.TeamID, Team: abbrevs[row.TeamID],
			LastGame: pgconv.FormatDate(row.LastGameDate),
			Status:   r.label(row.PlayerID),
		})
	}
	return capRows(out, func(kept []researchPlayerRow, omitted int) any {
		return struct {
			AsOf    string              `json:"as_of"`
			Players []researchPlayerRow `json:"players"`
			Omitted int                 `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), kept, omitted}
	})
}

// likeEscaper escapes LIKE's wildcards and its escape character, so a
// searched name matches literally.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string { return likeEscaper.Replace(s) }

// ----------------------------------------------------------------------------
// player_game_log
// ----------------------------------------------------------------------------

type skaterGameRow struct {
	Date      string `json:"date"`
	Opponent  string `json:"opponent"`
	Home      bool   `json:"home"`
	G         int16  `json:"g"`
	A         int16  `json:"a"`
	PlusMinus int16  `json:"plus_minus"`
	PIM       int16  `json:"pim"`
	PPP       int16  `json:"ppp"`
	SOG       int16  `json:"sog"`
	TOI       string `json:"toi"`
}

type goalieGameRow struct {
	Date     string `json:"date"`
	Opponent string `json:"opponent"`
	Home     bool   `json:"home"`
	Decision string `json:"decision,omitempty"`
	Shots    int32  `json:"shots_against"`
	Saves    int32  `json:"saves"`
	GA       int16  `json:"ga"`
	TOI      string `json:"toi"`
}

func (r researcher) playerGameLog(ctx context.Context, a PlayerGameLogArgs) (string, error) {
	if err := requirePlayerID("player_id", a.PlayerID); err != nil {
		return "", err
	}
	games, err := boundedInt("games", a.Games, defaultGameLogGames, 1, maxGameLogGames)
	if err != nil {
		return "", err
	}
	p, err := r.lookupPlayer(ctx, a.PlayerID)
	if err != nil {
		return "", err
	}
	abbrevs, err := r.teamAbbrevs(ctx)
	if err != nil {
		return "", err
	}
	if isGoalie(p) {
		return r.goalieGameLog(ctx, p, games, abbrevs)
	}
	rows, err := r.q.ListSimResearchSkaterGameLog(ctx, sqlcdb.ListSimResearchSkaterGameLogParams{
		PlayerID: p.ID, Season: r.season, BeforeDate: r.asOf, MaxRows: games,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research skater game log: %w", err)
	}
	out := make([]skaterGameRow, 0, len(rows))
	for _, g := range rows {
		out = append(out, skaterGameRow{
			Date: pgconv.FormatDate(g.GameDate), Opponent: teamLabel(abbrevs, g.OpponentID), Home: g.IsHome,
			G: g.Goals, A: g.Assists, PlusMinus: g.PlusMinus, PIM: g.PenaltyMinutes,
			PPP: g.PowerPlayPoints, SOG: g.ShotsOnGoal, TOI: toiPerGame(int64(g.TOISeconds), 1),
		})
	}
	return capRows(out, gameLogBuilder[skaterGameRow](r, p))
}

func (r researcher) goalieGameLog(ctx context.Context, p sqlcdb.Player, games int32, abbrevs map[int64]string) (string, error) {
	rows, err := r.q.ListSimResearchGoalieGameLog(ctx, sqlcdb.ListSimResearchGoalieGameLogParams{
		PlayerID: p.ID, Season: r.season, BeforeDate: r.asOf, MaxRows: games,
	})
	if err != nil {
		return "", fmt.Errorf("simulation: research goalie game log: %w", err)
	}
	out := make([]goalieGameRow, 0, len(rows))
	for _, g := range rows {
		row := goalieGameRow{
			Date: pgconv.FormatDate(g.GameDate), Opponent: teamLabel(abbrevs, g.OpponentID), Home: g.IsHome,
			Shots: g.ShotsAgainst, Saves: g.Saves, GA: g.GoalsAgainst, TOI: toiPerGame(int64(g.TOISeconds), 1),
		}
		if g.Decision.Valid {
			row.Decision = string(g.Decision.GoalieDecision)
		}
		out = append(out, row)
	}
	return capRows(out, gameLogBuilder[goalieGameRow](r, p))
}

// gameLogBuilder is the player_game_log result around the kept rows.
func gameLogBuilder[T any](r researcher, p sqlcdb.Player) func([]T, int) any {
	return func(kept []T, omitted int) any {
		return struct {
			AsOf     string `json:"as_of"`
			PlayerID int64  `json:"player_id"`
			Player   string `json:"player"`
			Position string `json:"position"`
			Games    []T    `json:"games"`
			Omitted  int    `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), p.ID, playerName(p), pgconv.FormatPlayerPosition(p.Position), kept, omitted}
	}
}

// teamLabel is a team's abbreviation, or its ID when the season has none.
func teamLabel(abbrevs map[int64]string, id int64) string {
	if a, ok := abbrevs[id]; ok {
		return a
	}
	return fmt.Sprintf("team %d", id)
}

// ----------------------------------------------------------------------------
// player_stats_to_date
// ----------------------------------------------------------------------------

type playerStatsRow struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Position string `json:"position"`
	Status   string `json:"status,omitempty"`
	Season   any    `json:"season"`
	Recent   any    `json:"recent"`
}

func (r researcher) playerStatsToDate(ctx context.Context, a PlayerStatsToDateArgs) (string, error) {
	if len(a.PlayerIDs) == 0 || len(a.PlayerIDs) > maxStatsPlayers {
		return "", argErrorf("player_ids must list 1 to %d players (got %d)", maxStatsPlayers, len(a.PlayerIDs))
	}
	for _, id := range a.PlayerIDs {
		if err := requirePlayerID("player_ids", id); err != nil {
			return "", err
		}
	}
	recentDays, err := boundedInt("recent_days", a.RecentDays, defaultRecentDays, 1, maxRecentDays)
	if err != nil {
		return "", err
	}
	players, err := loadPlayersByIDs(ctx, r.q, a.PlayerIDs)
	if err != nil {
		return "", fmt.Errorf("simulation: research player lookup: %w", err)
	}
	for _, id := range a.PlayerIDs {
		if _, ok := players[id]; !ok {
			return "", argErrorf("unknown player_id %d", id)
		}
	}
	lines, err := r.statLines(ctx, a.PlayerIDs, players, recentDays)
	if err != nil {
		return "", err
	}
	out := make([]playerStatsRow, 0, len(a.PlayerIDs))
	seen := make(map[int64]bool, len(a.PlayerIDs))
	for _, id := range a.PlayerIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		p := players[id]
		l := lines[id]
		out = append(out, playerStatsRow{
			ID: id, Name: playerName(p), Position: pgconv.FormatPlayerPosition(p.Position),
			Status: r.label(id), Season: l.season, Recent: l.recent,
		})
	}
	return capRows(out, func(kept []playerStatsRow, omitted int) any {
		return struct {
			AsOf       string           `json:"as_of"`
			RecentDays int32            `json:"recent_days"`
			Players    []playerStatsRow `json:"players"`
			Omitted    int              `json:"omitted_rows,omitempty"`
		}{r.asOfLabel(), recentDays, kept, omitted}
	})
}

// statLine is one player's season-to-date and recent-window totals: a
// researchSkaterLine or a researchGoalieLine each, by the player's position.
type statLine struct {
	season, recent any
	// sort keys for free_agents, by window.
	seasonKeys, recentKeys map[string]float64
}

// statLines loads the season and recent lines of ids (all in players),
// zeroed for a player without a game before the sim date.
func (r researcher) statLines(ctx context.Context, ids []int64, players map[int64]sqlcdb.Player, recentDays int32) (map[int64]statLine, error) {
	var skaters, goalies []int64
	for _, id := range ids {
		if isGoalie(players[id]) {
			goalies = append(goalies, id)
		} else {
			skaters = append(skaters, id)
		}
	}
	out := make(map[int64]statLine, len(ids))
	for _, id := range skaters {
		out[id] = skaterStatLine(sqlcdb.ListSimResearchSkaterTotalsRow{})
	}
	for _, id := range goalies {
		out[id] = goalieStatLine(sqlcdb.ListSimResearchGoalieTotalsRow{})
	}
	from := r.recentFrom(recentDays)
	if len(skaters) > 0 {
		rows, err := r.q.ListSimResearchSkaterTotals(ctx, sqlcdb.ListSimResearchSkaterTotalsParams{
			PlayerIds: skaters, Season: r.season, BeforeDate: r.asOf, RecentFrom: from,
		})
		if err != nil {
			return nil, fmt.Errorf("simulation: research skater totals: %w", err)
		}
		for _, row := range rows {
			out[row.PlayerID] = skaterStatLine(row)
		}
	}
	if len(goalies) > 0 {
		rows, err := r.q.ListSimResearchGoalieTotals(ctx, sqlcdb.ListSimResearchGoalieTotalsParams{
			PlayerIds: goalies, Season: r.season, BeforeDate: r.asOf, RecentFrom: from,
		})
		if err != nil {
			return nil, fmt.Errorf("simulation: research goalie totals: %w", err)
		}
		for _, row := range rows {
			out[row.PlayerID] = goalieStatLine(row)
		}
	}
	return out, nil
}

func skaterStatLine(t sqlcdb.ListSimResearchSkaterTotalsRow) statLine {
	season := researchSkaterLine{
		GP: t.Games, G: t.Goals, A: t.Assists, PTS: t.Goals + t.Assists, PlusMinus: t.PlusMinus,
		PIM: t.PIM, PPP: t.PPP, SOG: t.SOG, TOIPerGame: toiPerGame(t.TOISeconds, t.Games),
	}
	recent := researchSkaterLine{
		GP: t.RecentGames, G: t.RecentGoals, A: t.RecentAssists, PTS: t.RecentGoals + t.RecentAssists,
		PlusMinus: t.RecentPlusMinus, PIM: t.RecentPim, PPP: t.RecentPpp, SOG: t.RecentSog,
		TOIPerGame: toiPerGame(t.RecentToiSeconds, t.RecentGames),
	}
	return statLine{season: season, recent: recent, seasonKeys: skaterKeys(season), recentKeys: skaterKeys(recent)}
}

func goalieStatLine(t sqlcdb.ListSimResearchGoalieTotalsRow) statLine {
	season := newResearchGoalieLine(t.Games, t.Wins, t.Losses, t.OtLosses, t.GoalsAgainst, t.ShotsAgainst, t.Saves, t.TOISeconds)
	recent := newResearchGoalieLine(t.RecentGames, t.RecentWins, t.RecentLosses, t.RecentOtLosses,
		t.RecentGoalsAgainst, t.RecentShotsAgainst, t.RecentSaves, t.RecentToiSeconds)
	return statLine{season: season, recent: recent, seasonKeys: goalieKeys(season), recentKeys: goalieKeys(recent)}
}

// ----------------------------------------------------------------------------
// prior_season_stats
// ----------------------------------------------------------------------------

type priorSeasonRow struct {
	Season int32 `json:"season"`
	Line   any   `json:"stats"`
}

func (r researcher) priorSeasonStats(ctx context.Context, a PriorSeasonStatsArgs) (string, error) {
	if err := requirePlayerID("player_id", a.PlayerID); err != nil {
		return "", err
	}
	n, err := boundedInt("seasons", a.Seasons, defaultPriorSeasons, 1, maxPriorSeasons)
	if err != nil {
		return "", err
	}
	p, err := r.lookupPlayer(ctx, a.PlayerID)
	if err != nil {
		return "", err
	}
	minSeason := r.season - n*seasonIDStep
	var out []priorSeasonRow
	if isGoalie(p) {
		rows, err := r.q.ListSimResearchGoalieSeasons(ctx, sqlcdb.ListSimResearchGoalieSeasonsParams{
			PlayerID: p.ID, Season: r.season, MinSeason: minSeason, BeforeDate: r.asOf,
		})
		if err != nil {
			return "", fmt.Errorf("simulation: research goalie seasons: %w", err)
		}
		for _, s := range rows {
			out = append(out, priorSeasonRow{Season: s.Season,
				Line: newResearchGoalieLine(s.Games, s.Wins, s.Losses, s.OtLosses, s.GoalsAgainst, s.ShotsAgainst, s.Saves, s.TOISeconds)})
		}
	} else {
		rows, err := r.q.ListSimResearchSkaterSeasons(ctx, sqlcdb.ListSimResearchSkaterSeasonsParams{
			PlayerID: p.ID, Season: r.season, MinSeason: minSeason, BeforeDate: r.asOf,
		})
		if err != nil {
			return "", fmt.Errorf("simulation: research skater seasons: %w", err)
		}
		for _, s := range rows {
			out = append(out, priorSeasonRow{Season: s.Season, Line: researchSkaterLine{
				GP: s.Games, G: s.Goals, A: s.Assists, PTS: s.Goals + s.Assists, PlusMinus: s.PlusMinus,
				PIM: s.PIM, PPP: s.PPP, SOG: s.SOG, TOIPerGame: toiPerGame(s.TOISeconds, s.Games),
			}})
		}
	}
	return capRows(out, func(kept []priorSeasonRow, omitted int) any {
		return struct {
			PlayerID int64            `json:"player_id"`
			Player   string           `json:"player"`
			Position string           `json:"position"`
			Seasons  []priorSeasonRow `json:"seasons"`
			Omitted  int              `json:"omitted_rows,omitempty"`
		}{p.ID, playerName(p), pgconv.FormatPlayerPosition(p.Position), emptyIfNil(kept), omitted}
	})
}

// emptyIfNil keeps an empty list a JSON [] rather than null.
func emptyIfNil[T any](rows []T) []T {
	if rows == nil {
		return []T{}
	}
	return rows
}
