package usagefeature

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/playerfeature"
)

// gamePlayer keys a row by game and player (or club).
type gamePlayer struct{ game, player int64 }

// season is a normalized input: final games in date order, each row
// indexed by game and player.
type season struct {
	games        []Game
	order        map[int64]int // final game ID -> index in games
	skaters      []SkaterGame  // final games, game order then player
	strength     map[gamePlayer]SkaterStrength
	clubStrength map[gamePlayer]ClubStrength // by game and club
	attempts     map[gamePlayer]int
	pairs        map[gamePlayer][]Pair
	goalies      []GoalieGame                // final games, game order then player
	clubGoalies  map[gamePlayer][]GoalieGame // by game and club
}

// Extract computes the usage features of one season up to in.Cutoff. Only
// rows of final games count; a row of a game outside in.Games, a duplicate
// row or a game dated after the cutoff is an error. The result does not
// depend on the order of the input slices.
func Extract(in Input) (Features, error) {
	s, err := normalize(in)
	if err != nil {
		return Features{}, err
	}
	return Features{
		Season:             in.Season,
		Cutoff:             dateOnly(in.Cutoff),
		CalculationVersion: CalculationVersion,
		Skaters:            s.skaterUsage(),
		Goalies:            s.goalieUsage(),
	}, nil
}

func normalize(in Input) (*season, error) {
	cutoff := dateOnly(in.Cutoff)
	games := slices.Clone(in.Games)
	slices.SortFunc(games, func(a, b Game) int {
		return cmp.Or(a.Date.Compare(b.Date), cmp.Compare(a.ID, b.ID))
	})
	s := &season{order: map[int64]int{}}
	known := map[int64]bool{}
	for _, g := range games {
		if known[g.ID] {
			return nil, fmt.Errorf("game %d listed twice", g.ID)
		}
		if g.Date.After(cutoff) {
			return nil, fmt.Errorf("game %d dated %s after the cutoff %s",
				g.ID, g.Date.Format(time.DateOnly), cutoff.Format(time.DateOnly))
		}
		known[g.ID] = true
		if g.State == playerfeature.GameFinal {
			s.order[g.ID] = len(s.games)
			s.games = append(s.games, g)
		}
	}
	return s, s.indexRows(in, known)
}

func (s *season) indexRows(in Input, known map[int64]bool) error {
	var err error
	if s.skaters, err = finalRows(s, known, in.Skaters, "skater", func(r SkaterGame) gamePlayer {
		return gamePlayer{r.GameID, r.PlayerID}
	}); err != nil {
		return err
	}
	if s.goalies, err = finalRows(s, known, in.Goalies, "goalie", func(r GoalieGame) gamePlayer {
		return gamePlayer{r.GameID, r.PlayerID}
	}); err != nil {
		return err
	}
	if s.strength, err = indexRows(s, known, in.SkaterStrength, "skater strength", func(r SkaterStrength) gamePlayer {
		return gamePlayer{r.GameID, r.PlayerID}
	}); err != nil {
		return err
	}
	if s.clubStrength, err = indexRows(s, known, in.ClubStrength, "club strength", func(r ClubStrength) gamePlayer {
		return gamePlayer{r.GameID, r.TeamID}
	}); err != nil {
		return err
	}
	attempts, err := indexRows(s, known, in.ShotAttempts, "shot attempts", func(r ShotAttempts) gamePlayer {
		return gamePlayer{r.GameID, r.PlayerID}
	})
	if err != nil {
		return err
	}
	s.attempts = make(map[gamePlayer]int, len(attempts))
	for k, r := range attempts {
		s.attempts[k] = r.Attempts
	}
	if s.pairs, err = groupPairs(s, known, in.Pairs); err != nil {
		return err
	}
	s.clubGoalies = map[gamePlayer][]GoalieGame{}
	for _, g := range s.goalies {
		key := gamePlayer{g.GameID, g.TeamID}
		s.clubGoalies[key] = append(s.clubGoalies[key], g)
	}
	return nil
}

// finalRows keeps the rows of final games in game order then player,
// refusing a row of an unknown game and a duplicate.
func finalRows[R any](s *season, known map[int64]bool, rows []R, kind string, key func(R) gamePlayer) ([]R, error) {
	byKey, err := indexRows(s, known, rows, kind, key)
	if err != nil {
		return nil, err
	}
	kept := make([]R, 0, len(byKey))
	for _, r := range byKey {
		kept = append(kept, r)
	}
	slices.SortFunc(kept, func(a, b R) int {
		ka, kb := key(a), key(b)
		return cmp.Or(cmp.Compare(s.order[ka.game], s.order[kb.game]), cmp.Compare(ka.player, kb.player))
	})
	return kept, nil
}

// indexRows indexes the rows of final games by key, refusing a row of an
// unknown game and a duplicate; rows of other games are dropped.
func indexRows[R any](s *season, known map[int64]bool, rows []R, kind string, key func(R) gamePlayer) (map[gamePlayer]R, error) {
	byKey := make(map[gamePlayer]R, len(rows))
	for _, r := range rows {
		k := key(r)
		if !known[k.game] {
			return nil, fmt.Errorf("%s row of unknown game %d", kind, k.game)
		}
		if _, final := s.order[k.game]; !final {
			continue
		}
		if _, dup := byKey[k]; dup {
			return nil, fmt.Errorf("%s row of %d listed twice in game %d", kind, k.player, k.game)
		}
		byKey[k] = r
	}
	return byKey, nil
}

func groupPairs(s *season, known map[int64]bool, rows []Pair) (map[gamePlayer][]Pair, error) {
	type pairKey struct{ game, player, teammate int64 }
	seen := map[pairKey]bool{}
	pairs := map[gamePlayer][]Pair{}
	for _, p := range rows {
		if !known[p.GameID] {
			return nil, fmt.Errorf("pair row of unknown game %d", p.GameID)
		}
		if _, final := s.order[p.GameID]; !final {
			continue
		}
		k := pairKey{p.GameID, p.PlayerID, p.TeammateID}
		if seen[k] {
			return nil, fmt.Errorf("pair %d-%d listed twice in game %d", p.PlayerID, p.TeammateID, p.GameID)
		}
		seen[k] = true
		key := gamePlayer{p.GameID, p.PlayerID}
		pairs[key] = append(pairs[key], p)
	}
	return pairs, nil
}

// windowTail returns the last w.Games() items (all for the season or when
// fewer).
func windowTail[R any](rows []R, w playerfeature.Window) []R {
	if n := w.Games(); n > 0 && len(rows) > n {
		return rows[len(rows)-n:]
	}
	return rows
}

// byPlayer groups rows by player in ID order, each in input order.
func byPlayer[R any](rows []R, player func(R) int64) [][]R {
	groups := map[int64][]R{}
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

func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}
