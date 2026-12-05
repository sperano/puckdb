package playerfeature

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

// Compute builds the features of one season up to in.Cutoff. Only rows of
// final games count; a row naming a game outside in.Games, or a game dated
// after the cutoff, is an error (the input queries never return one). The
// result does not depend on the order of the input slices.
func Compute(in Input) (Features, error) {
	revision := in.Revision
	in, err := normalize(in)
	if err != nil {
		return Features{}, err
	}
	hash, err := inputHash(in)
	if err != nil {
		return Features{}, err
	}
	gameIndex := indexGames(in.Games)
	return Features{
		Season:             in.Season,
		Cutoff:             in.Cutoff,
		CalculationVersion: CalculationVersion,
		InputHash:          hash,
		InputRevision:      revision,
		Coverage:           coverage(in),
		Skaters:            skaterLines(in, gameIndex),
		Goalies:            goalieLines(in, gameIndex),
	}, nil
}

// normalize checks the input and returns it in canonical order: games by
// date then ID, rows by game order then player, with the rows of games that
// are not final left out.
func normalize(in Input) (Input, error) {
	games := slices.Clone(in.Games)
	slices.SortFunc(games, compareGames)
	final := make(map[int64]int, len(games))
	known := make(map[int64]bool, len(games))
	for i, g := range games {
		if known[g.ID] {
			return Input{}, fmt.Errorf("game %d listed twice", g.ID)
		}
		if g.Date.After(in.Cutoff) {
			return Input{}, fmt.Errorf("game %d dated %s after the cutoff %s",
				g.ID, g.Date.Format(time.DateOnly), in.Cutoff.Format(time.DateOnly))
		}
		known[g.ID] = true
		if g.State == GameFinal {
			final[g.ID] = i
		}
	}
	skaters, err := finalRows(in.Skaters, known, final, func(r SkaterGame) (int64, int64) { return r.GameID, r.PlayerID })
	if err != nil {
		return Input{}, err
	}
	goalies, err := finalRows(in.Goalies, known, final, func(r GoalieGame) (int64, int64) { return r.GameID, r.PlayerID })
	if err != nil {
		return Input{}, err
	}
	return Input{Season: in.Season, Cutoff: dateOnly(in.Cutoff), Games: games, Skaters: skaters, Goalies: goalies}, nil
}

func compareGames(a, b Game) int {
	return cmp.Or(a.Date.Compare(b.Date), cmp.Compare(a.ID, b.ID))
}

// finalRows keeps the rows of final games, sorted by game order then
// player, and refuses a row of an unknown game or a duplicate row of a
// final game (rows of other games are dropped unchecked).
func finalRows[R any](rows []R, known map[int64]bool, final map[int64]int, key func(R) (int64, int64)) ([]R, error) {
	kept := make([]R, 0, len(rows))
	for _, r := range rows {
		gameID, _ := key(r)
		if !known[gameID] {
			return nil, fmt.Errorf("box-score row of unknown game %d", gameID)
		}
		if _, ok := final[gameID]; ok {
			kept = append(kept, r)
		}
	}
	slices.SortFunc(kept, func(a, b R) int {
		ga, pa := key(a)
		gb, pb := key(b)
		return cmp.Or(cmp.Compare(final[ga], final[gb]), cmp.Compare(pa, pb))
	})
	for i := 1; i < len(kept); i++ {
		g0, p0 := key(kept[i-1])
		g1, p1 := key(kept[i])
		if g0 == g1 && p0 == p1 {
			return nil, fmt.Errorf("player %d listed twice in game %d", p1, g1)
		}
	}
	return kept, nil
}

func indexGames(games []Game) map[int64]Game {
	index := make(map[int64]Game, len(games))
	for _, g := range games {
		index[g.ID] = g
	}
	return index
}

// coverage counts the input's games by state and box-score completeness.
// A goalie row counts whether or not that goalie played: a club's box score
// always lists its dressed goalies.
func coverage(in Input) Coverage {
	skaterClubs := clubsByGame(in.Skaters, func(r SkaterGame) (int64, int64) { return r.GameID, r.TeamID })
	goalieClubs := clubsByGame(in.Goalies, func(r GoalieGame) (int64, int64) { return r.GameID, r.TeamID })
	var c Coverage
	for _, g := range in.Games {
		switch g.State {
		case GameUnfinished:
			c.UnfinishedGames++
			continue
		case GameCalledOff:
			continue
		}
		c.FinalGames++
		c.LatestGameDate = g.Date // games are in date order
		skaters, goalies := skaterClubs[g.ID], goalieClubs[g.ID]
		switch {
		case len(skaters) == 0 && len(goalies) == 0:
			c.MissingGames++
		case skaters[g.HomeTeamID] && skaters[g.AwayTeamID] && goalies[g.HomeTeamID] && goalies[g.AwayTeamID]:
			c.CompleteGames++
		default:
			c.PartialGames++
		}
	}
	return c
}

func clubsByGame[R any](rows []R, key func(R) (int64, int64)) map[int64]map[int64]bool {
	clubs := make(map[int64]map[int64]bool)
	for _, r := range rows {
		gameID, teamID := key(r)
		if clubs[gameID] == nil {
			clubs[gameID] = make(map[int64]bool)
		}
		clubs[gameID][teamID] = true
	}
	return clubs
}

// byPlayer groups rows by player, players in ID order, each player's rows
// in the (game) order of rows.
func byPlayer[R any](rows []R, player func(R) int64) [][]R {
	groups := make(map[int64][]R)
	for _, r := range rows {
		groups[player(r)] = append(groups[player(r)], r)
	}
	ids := make([]int64, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	out := make([][]R, len(ids))
	for i, id := range ids {
		out[i] = groups[id]
	}
	return out
}

// windowRows returns the rows of one window: all of them for the season,
// else the last w.Games() (all of them when the player has fewer).
func windowRows[R any](rows []R, w Window) []R {
	if n := w.Games(); n > 0 && len(rows) > n {
		return rows[len(rows)-n:]
	}
	return rows
}

func span(w Window, games []Game, lastTeamID int64) Span {
	return Span{
		Window: w, TeamID: lastTeamID, GamesPlayed: len(games),
		FirstGameDate: games[0].Date, LastGameDate: games[len(games)-1].Date,
	}
}

// sortLines orders lines by player, then by window in Windows order.
func sortLines[L any](lines []L, key func(L) (int64, Window)) {
	slices.SortFunc(lines, func(a, b L) int {
		pa, wa := key(a)
		pb, wb := key(b)
		return cmp.Or(cmp.Compare(pa, pb), cmp.Compare(slices.Index(windows[:], wa), slices.Index(windows[:], wb)))
	})
}
