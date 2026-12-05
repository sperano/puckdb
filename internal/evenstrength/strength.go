package evenstrength

import (
	"cmp"
	"maps"
	"slices"
)

// Strength is one club's manpower situation during a segment.
type Strength int

const (
	// StrengthOther is any segment that is not a regular even-strength,
	// power-play or short-handed one: a pulled goalie, too many or too few
	// skaters, or a club alone on the ice in the shift chart.
	StrengthOther Strength = iota
	// StrengthEven is even strength, as Derive counts it.
	StrengthEven
	// StrengthPowerPlay is more skaters than the opponent, 3 through 5 on
	// each side, both goalies in.
	StrengthPowerPlay
	// StrengthShortHanded is the opponent's power play.
	StrengthShortHanded
)

// StrengthTOI is time on ice by strength, in seconds.
type StrengthTOI struct {
	Even, PowerPlay, ShortHanded int32
}

func (s *StrengthTOI) add(strength Strength, seconds int32) {
	switch strength {
	case StrengthEven:
		s.Even += seconds
	case StrengthPowerPlay:
		s.PowerPlay += seconds
	case StrengthShortHanded:
		s.ShortHanded += seconds
	}
}

// SkaterStrength is a skater's time on ice by strength for one club.
type SkaterStrength struct {
	PlayerID int64
	TeamID   int64
	StrengthTOI
}

// ClubStrength is the time a club spent in each strength, whoever was on
// the ice: the denominator of a skater's share of it.
type ClubStrength struct {
	TeamID int64
	StrengthTOI
}

// StrengthTotals is one game's time on ice by strength, skaters sorted by
// player then club, clubs by ID.
type StrengthTotals struct {
	Skaters []SkaterStrength
	Clubs   []ClubStrength
}

// DeriveStrength computes one game's time on ice by strength from its
// shifts, with the same segments as Derive: its even-strength seconds equal
// Derive's for every skater. A skater is listed only when some of his time
// falls in a classified strength, so a chart whose every segment is
// StrengthOther (a club's goalie shifts absent) lists no skater instead of
// reading as zero time in each strength; clubs are listed whenever on the
// ice.
func DeriveStrength(shifts []Shift) StrengthTotals {
	type playerClub struct{ player, team int64 }
	skaters := map[playerClub]*StrengthTOI{}
	clubs := map[int64]*StrengthTOI{}
	for _, periodShifts := range shiftsByPeriod(shifts) {
		bounds, segments := periodSegments(periodShifts)
		for i, players := range segments {
			seconds := bounds[i+1] - bounds[i]
			strengths := clubStrengths(players)
			for team, strength := range strengths {
				entry(clubs, team).add(strength, seconds)
			}
			for _, p := range players {
				if p.isSkater && strengths[p.teamID] != StrengthOther {
					entry(skaters, playerClub{p.playerID, p.teamID}).add(strengths[p.teamID], seconds)
				}
			}
		}
	}
	totals := StrengthTotals{
		Skaters: make([]SkaterStrength, 0, len(skaters)),
		Clubs:   make([]ClubStrength, 0, len(clubs)),
	}
	for k, toi := range skaters {
		totals.Skaters = append(totals.Skaters, SkaterStrength{PlayerID: k.player, TeamID: k.team, StrengthTOI: *toi})
	}
	slices.SortFunc(totals.Skaters, func(a, b SkaterStrength) int {
		return cmp.Or(cmp.Compare(a.PlayerID, b.PlayerID), cmp.Compare(a.TeamID, b.TeamID))
	})
	for _, team := range slices.Sorted(maps.Keys(clubs)) {
		totals.Clubs = append(totals.Clubs, ClubStrength{TeamID: team, StrengthTOI: *clubs[team]})
	}
	return totals
}

func entry[K comparable](m map[K]*StrengthTOI, key K) *StrengthTOI {
	if m[key] == nil {
		m[key] = &StrengthTOI{}
	}
	return m[key]
}

// clubStrengths classifies one segment for each club on the ice. Every
// club gets StrengthOther unless exactly two clubs are on, each with one
// goalie and 3 through 5 skaters.
func clubStrengths(players []onIce) map[int64]Strength {
	counts := clubCounts(players)
	strengths := make(map[int64]Strength, len(counts))
	for team := range counts {
		strengths[team] = StrengthOther
	}
	if len(counts) != clubsOnIce {
		return strengths
	}
	for _, c := range counts {
		if c.goalies != goaliesInNet || c.skaters < minEvenSkaters || c.skaters > maxEvenSkaters {
			return strengths
		}
	}
	for team, own := range counts {
		for other, opponent := range counts {
			if other == team {
				continue
			}
			switch {
			case own.skaters > opponent.skaters:
				strengths[team] = StrengthPowerPlay
			case own.skaters < opponent.skaters:
				strengths[team] = StrengthShortHanded
			default:
				strengths[team] = StrengthEven
			}
		}
	}
	return strengths
}

// manpower is one club's players on the ice during a segment.
type manpower struct{ skaters, goalies int }

func clubCounts(players []onIce) map[int64]manpower {
	byTeam := map[int64]manpower{}
	for _, p := range players {
		m := byTeam[p.teamID]
		if p.isSkater {
			m.skaters++
		} else {
			m.goalies++
		}
		byTeam[p.teamID] = m
	}
	return byTeam
}
