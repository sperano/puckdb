package evenstrength

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const a4 = 24

// specialTeams is period 1 of a game: 40 s of 3v3, 60 s of a home 4v3
// power play (h4 joins), then 20 s with the away goalie pulled for a4;
// period 2 has 30 s with only the home club in the shift chart and one
// shift with a garbled clock.
func specialTeams() []Shift {
	return []Shift{
		skater(h1, homeClub, 1, "00:00", "02:00"),
		skater(h2, homeClub, 1, "00:00", "02:00"),
		skater(h3, homeClub, 1, "00:00", "02:00"),
		skater(h4, homeClub, 1, "00:40", "02:00"),
		goalie(homeGoalie, homeClub, 1, "00:00", "02:00"),
		skater(a1, awayClub, 1, "00:00", "02:00"),
		skater(a2, awayClub, 1, "00:00", "02:00"),
		skater(a3, awayClub, 1, "00:00", "02:00"),
		goalie(awayGoalie, awayClub, 1, "00:00", "01:40"),
		skater(a4, awayClub, 1, "01:40", "02:00"),
		skater(h1, homeClub, 2, "00:00", "00:30"),
		goalie(homeGoalie, homeClub, 2, "00:00", "00:30"),
		skater(a1, awayClub, 2, "0:3x", "01:00"),
	}
}

func TestDeriveStrength_ClassifiesEachClubsSegments(t *testing.T) {
	got := DeriveStrength(specialTeams())

	assert.Equal(t, []SkaterStrength{
		{h1, homeClub, StrengthTOI{Even: 40, PowerPlay: 60}},
		{h2, homeClub, StrengthTOI{Even: 40, PowerPlay: 60}},
		{h3, homeClub, StrengthTOI{Even: 40, PowerPlay: 60}},
		{h4, homeClub, StrengthTOI{PowerPlay: 60}},
		{a1, awayClub, StrengthTOI{Even: 40, ShortHanded: 60}},
		{a2, awayClub, StrengthTOI{Even: 40, ShortHanded: 60}},
		{a3, awayClub, StrengthTOI{Even: 40, ShortHanded: 60}},
	}, got.Skaters, "pulled-goalie and one-club segments count in no strength, and a4 played only those")
	assert.Equal(t, []ClubStrength{
		{homeClub, StrengthTOI{Even: 40, PowerPlay: 60}},
		{awayClub, StrengthTOI{Even: 40, ShortHanded: 60}},
	}, got.Clubs)
}

func TestDeriveStrength_EvenSecondsMatchDerive(t *testing.T) {
	for name, shifts := range map[string][]Shift{"3v3": threeOnThree(), "special teams": specialTeams()} {
		even := map[[2]int64]int32{}
		for _, s := range DeriveStrength(shifts).Skaters {
			if s.Even > 0 {
				even[[2]int64{s.PlayerID, s.TeamID}] = s.Even
			}
		}
		derived := map[[2]int64]int32{}
		for _, s := range Derive(shifts, nil).Skaters {
			derived[[2]int64{s.PlayerID, s.TeamID}] = s.TOISeconds
		}
		assert.Equal(t, derived, even, name)
	}
}

func TestDeriveStrength_TooManySkatersIsOther(t *testing.T) {
	shifts := []Shift{goalie(homeGoalie, homeClub, 1, "00:00", "00:10"), goalie(awayGoalie, awayClub, 1, "00:00", "00:10")}
	for _, p := range []int64{h1, h2, h3, h4, 15, 16} {
		shifts = append(shifts, skater(p, homeClub, 1, "00:00", "00:10"))
	}
	for _, p := range []int64{a1, a2, a3, a4, 25} {
		shifts = append(shifts, skater(p, awayClub, 1, "00:00", "00:10"))
	}
	got := DeriveStrength(shifts)
	assert.Equal(t, []ClubStrength{{TeamID: homeClub}, {TeamID: awayClub}}, got.Clubs,
		"six skaters against five is no power play")
}

func TestDeriveStrength_ChartWithoutAGoalieListsNoSkater(t *testing.T) {
	shifts := []Shift{goalie(homeGoalie, homeClub, 1, "00:00", "01:00")}
	for _, p := range []int64{h1, h2, h3} {
		shifts = append(shifts, skater(p, homeClub, 1, "00:00", "01:00"))
	}
	for _, p := range []int64{a1, a2, a3} {
		shifts = append(shifts, skater(p, awayClub, 1, "00:00", "01:00"))
	}
	got := DeriveStrength(shifts)
	assert.Empty(t, got.Skaters, "the away goalie's shifts are absent, so no segment is classified")
	assert.Equal(t, []ClubStrength{{TeamID: homeClub}, {TeamID: awayClub}}, got.Clubs)
}
