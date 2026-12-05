package planner

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
)

// Each test player plays for his own NHL club, so a game is per player.
func skater(id int, slot string, positions ...string) RosterPlayer {
	return RosterPlayer{YahooPlayerID: id, Name: "P" + string(rune('A'+id%26)), EligiblePositions: positions,
		Slot: slot, Availability: AvailableHealthy, NHLTeamID: int64(id)}
}

func withStatus(p RosterPlayer, a Availability) RosterPlayer {
	p.Availability = a
	return p
}

// gameAt is a playable game of club team on d starting at hour UTC.
func gameAt(team int, d time.Time, hour int) Game {
	return Game{ID: int64(team)*1000 + int64(d.Day()), HomeTeamID: int64(team), AwayTeamID: int64(team) + 500,
		Day: d, Start: d.Add(time.Duration(hour) * time.Hour), Playable: true}
}

// gamesFor gives every listed club a game on d at hour UTC.
func gamesFor(d time.Time, hour int, teams ...int) []Game {
	var games []Game
	for _, team := range teams {
		games = append(games, gameAt(team, d, hour))
	}
	return games
}

// morning is before any game of the day starts (08:00 PT on Dec 7).
var morning = time.Date(2026, 12, 7, 16, 0, 0, 0, time.UTC)

const eveningUTCHour = 24 + 1 // 17:00 PT, the next UTC day

func oneDay(t *testing.T, c Constraints, in StartsInput) DayStarts {
	t.Helper()
	in.From, in.To = day(12, 7), day(12, 7)
	if in.Now.IsZero() {
		in.Now = morning
	}
	report, err := AvailableStarts(c, in)
	require.NoError(t, err)
	require.Len(t, report.Current.Days, 1)
	return report.Current.Days[0]
}

func TestAvailableStartsCapsACongestedDayAtTheStartingSeats(t *testing.T) {
	c := testConstraints(t)
	roster := []RosterPlayer{
		skater(1, "C", "C"), skater(2, "C", "C"), skater(3, "LW", "LW"), skater(4, "RW", "RW"),
		skater(5, "D", "D"), skater(6, "D", "D"), skater(7, "Util", "C"), skater(8, "G", "G"),
		withStatus(skater(9, "BN", "C"), AvailableDayToDay), skater(10, "BN", "D"),
	}

	got := oneDay(t, c, StartsInput{Roster: roster, Games: gamesFor(day(12, 7), eveningUTCHour, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10)})

	assert.Equal(t, 8, got.Starts)
	assert.Equal(t, 0, got.Locked)
	assert.Len(t, got.Assignments, 8)
	assert.ElementsMatch(t, []int{9, 10}, got.BenchedWithGame, "the uncertain C and a D find no free seat")
	assert.Empty(t, got.Uncertain)
	assert.Equal(t, 0, got.OpenSlots)
}

func TestAvailableStartsMovesMultiPositionPlayers(t *testing.T) {
	snapshot := testSnapshot()
	snapshot.Rules.RosterSlots = []draft.RosterSlot{{Position: "C", Count: 1}, {Position: "LW", Count: 1}, {Position: "BN", Count: 2}}
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	// The C/LW comes first and would take the C seat on a greedy pass,
	// leaving the pure C on the bench.
	roster := []RosterPlayer{skater(1, "BN", "C", "LW"), skater(2, "BN", "C")}

	got := oneDay(t, c, StartsInput{Roster: roster, Games: gamesFor(day(12, 7), eveningUTCHour, 1, 2)})

	assert.Equal(t, 2, got.Starts)
	assert.ElementsMatch(t, []draft.SlotAssignment{{Slot: "C", YahooPlayerID: 2}, {Slot: "LW", YahooPlayerID: 1}}, got.Assignments)
	assert.Empty(t, got.BenchedWithGame)
}

func TestAvailableStartsHonorsLockedSlots(t *testing.T) {
	c := testConstraints(t)
	d := day(12, 7)
	now := d.Add(20 * time.Hour) // 12:00 PT
	roster := []RosterPlayer{
		skater(1, "C", "C"),                                 // started in C: locked start
		withStatus(skater(2, "C", "C"), AvailableOut),       // started in C while out: seat held, no start
		skater(3, "BN", "C", "LW"),                          // started on the bench: locked out
		withStatus(skater(4, "BN", "C"), AvailableDayToDay), // later game; loses Util to the healthy C
		skater(5, "Util", "LW"),                             // later game: may move from Util to LW
		skater(6, "BN", "C"),                                // later game: takes Util
	}
	games := append(gamesFor(d, 19, 1, 2, 3), gamesFor(d, eveningUTCHour, 4, 5, 6)...)

	got := oneDay(t, c, StartsInput{Now: now, Roster: roster, Games: games})

	assert.Equal(t, 3, got.Starts)
	assert.Equal(t, 1, got.Locked)
	assert.Equal(t, []int{3}, got.LockedOut)
	assert.Equal(t, []int{4}, got.BenchedWithGame)
	assert.ElementsMatch(t, []draft.SlotAssignment{
		{Slot: "C", Index: 0, YahooPlayerID: 1}, {Slot: "C", Index: 1, YahooPlayerID: 2},
		{Slot: "LW", Index: 0, YahooPlayerID: 5}, {Slot: "Util", Index: 0, YahooPlayerID: 6},
	}, got.Assignments)
	assert.Empty(t, got.Uncertain)
	assert.Equal(t, 4, got.OpenSlots, "RW, two D and G have nobody with a game")
}

func TestAvailableStartsCountsALockedDayToDayStarter(t *testing.T) {
	c := testConstraints(t)
	d := day(12, 7)
	now := d.Add(20 * time.Hour) // 12:00 PT
	roster := []RosterPlayer{withStatus(skater(1, "C", "C"), AvailableDayToDay), skater(2, "BN", "C")}
	games := append(gamesFor(d, 19, 1), gamesFor(d, eveningUTCHour, 2)...)

	got := oneDay(t, c, StartsInput{Now: now, Roster: roster, Games: games})

	assert.Equal(t, 2, got.Starts)
	assert.Equal(t, 1, got.Locked)
	assert.Equal(t, []int{1}, got.Uncertain)
	assert.ElementsMatch(t, []draft.SlotAssignment{
		{Slot: "C", Index: 0, YahooPlayerID: 1}, {Slot: "C", Index: 1, YahooPlayerID: 2},
	}, got.Assignments)
}

func TestAvailableStartsLocksGamesWithoutStartTimeOncePast(t *testing.T) {
	c := testConstraints(t)
	roster := []RosterPlayer{skater(1, "BN", "C")}
	games := []Game{
		{ID: 1, HomeTeamID: 1, AwayTeamID: 99, Day: day(12, 6), Playable: true},
		{ID: 2, HomeTeamID: 1, AwayTeamID: 99, Day: day(12, 7), Playable: true},
	}

	report, err := AvailableStarts(c, StartsInput{From: day(12, 6), To: day(12, 7), Now: morning, Roster: roster, Games: games})

	require.NoError(t, err)
	require.Len(t, report.Current.Days, 2)
	assert.Equal(t, 0, report.Current.Days[0].Starts)
	assert.Equal(t, []int{1}, report.Current.Days[0].LockedOut)
	assert.Equal(t, 1, report.Current.Days[1].Starts)
	assert.Equal(t, 1, report.Current.Starts)
}

func TestAvailableStartsSkipsPlayersWhoCannotStart(t *testing.T) {
	c := testConstraints(t)
	unmatched := skater(6, "BN", "C")
	unmatched.NHLTeamID = 0
	roster := []RosterPlayer{
		withStatus(skater(1, "IR", "C", "IR"), AvailableInjuredReserve),
		skater(2, "IR+", "D"), // healthy but still in a reserve slot
		withStatus(skater(3, "BN", "LW"), AvailableSuspended),
		skater(4, "BN"), // no Yahoo eligibility
		withStatus(skater(5, "BN", "RW"), AvailableUnknown),
		unmatched,
		skater(7, "BN", "D"), // his game is postponed
	}
	games := gamesFor(day(12, 7), eveningUTCHour, 1, 2, 3, 4, 5, 7)
	games[len(games)-1].Playable = false

	got := oneDay(t, c, StartsInput{Roster: roster, Games: games})

	assert.Equal(t, 1, got.Starts)
	assert.Equal(t, []int{5}, got.Uncertain)
	assert.Equal(t, []int{1, 2}, got.InReserve)
	assert.Equal(t, []int{3}, got.Unavailable)
	assert.Equal(t, []int{4}, got.Ineligible)
}

func TestAvailableStartsReportsUnscheduledPlayers(t *testing.T) {
	c := testConstraints(t)
	unmatched := skater(2, "BN", "C")
	unmatched.NHLTeamID = 0

	report, err := AvailableStarts(c, StartsInput{From: day(12, 7), To: day(12, 7), Now: morning,
		Roster: []RosterPlayer{skater(1, "C", "C"), unmatched}})

	require.NoError(t, err)
	assert.Equal(t, []int{2}, report.Unscheduled)
	assert.Nil(t, report.IfClaimsWin)
}

func TestAvailableStartsAppliesPendingClaimsFromTheirProcessDate(t *testing.T) {
	c := testConstraints(t)
	roster := []RosterPlayer{skater(1, "C", "C"), skater(2, "BN", "C"), withStatus(skater(3, "BN", "D"), AvailableOut)}
	claim := PendingClaim{Add: skater(4, "", "D"), DropYahooPlayerID: 3, ProcessDate: day(12, 8)}
	var games []Game
	for _, d := range []time.Time{day(12, 7), day(12, 8), day(12, 9)} {
		games = append(games, gamesFor(d, eveningUTCHour, 1, 3, 4)...)
	}

	report, err := AvailableStarts(c, StartsInput{From: day(12, 7), To: day(12, 9), Now: morning,
		Roster: roster, Games: games, Claims: []PendingClaim{claim}})

	require.NoError(t, err)
	assert.Equal(t, 3, report.Current.Starts)
	require.NotNil(t, report.IfClaimsWin)
	assert.Equal(t, []int{1, 2, 2}, dailyStarts(*report.IfClaimsWin))
	assert.Equal(t, 5, report.IfClaimsWin.Starts)
	assert.Equal(t, []int{3}, report.IfClaimsWin.Days[0].Unavailable, "the dropped player stays until the claim processes")
	assert.Empty(t, report.IfClaimsWin.Days[1].Unavailable)
	assert.Empty(t, report.ClaimIssues)
}

func TestAvailableStartsLeavesOutClaimsThatCannotProcess(t *testing.T) {
	c := testConstraints(t)
	var roster []RosterPlayer
	for id := 1; id <= c.ActiveRosterSize(); id++ {
		roster = append(roster, skater(id, "BN", "C"))
	}
	roster = append(roster, withStatus(skater(20, "IR", "C", "IR"), AvailableInjuredReserve))
	claims := []PendingClaim{
		{Add: skater(31, "", "D"), DropYahooPlayerID: 20, ProcessDate: day(12, 8)},
		{Add: skater(32, "", "D"), DropYahooPlayerID: 1, ProcessDate: day(12, 8)},
		{Add: skater(33, "", "D"), ProcessDate: day(12, 9)},
		{Add: skater(2, "", "C"), ProcessDate: day(12, 9)},
		{Add: skater(34, "", "D"), DropYahooPlayerID: 99, ProcessDate: day(12, 9)},
		{Add: skater(35, "", "D")},
		{Add: skater(36, "", "D"), DropYahooPlayerID: 1, ProcessDate: day(12, 9)},
	}

	report, err := AvailableStarts(c, StartsInput{From: day(12, 7), To: day(12, 9), Now: morning, Roster: roster, Claims: claims})

	require.NoError(t, err)
	require.NotNil(t, report.IfClaimsWin)
	assert.Equal(t, []string{
		"claim for PJ (Yahoo 35) not applied: no process date",
		"claim for PF (Yahoo 31) not applied: the active roster would hold 11 players, over its 10 seats",
		"claim for PH (Yahoo 33) not applied: the active roster would hold 11 players, over its 10 seats",
		"claim for PC (Yahoo 2) not applied: the player is already on the roster or claimed",
		"claim for PI (Yahoo 34) not applied: the dropped player (Yahoo 99) is not on the roster",
		"claim for PK (Yahoo 36) not applied: the dropped player (Yahoo 1) is not on the roster",
	}, report.ClaimIssues)
}

func TestAvailableStartsRejectsBlockedLeaguesAndBadWindows(t *testing.T) {
	blocked := ConstraintsFor(func() draft.RulesSnapshot {
		s := testSnapshot()
		delete(s.Rules.Settings, "waiver_time")
		return s
	}())
	_, err := AvailableStarts(blocked, StartsInput{From: day(12, 7), To: day(12, 7), Now: morning})
	require.ErrorIs(t, err, ErrUnsupportedLeague)

	c := testConstraints(t)
	for name, in := range map[string]StartsInput{
		"no clock":      {From: day(12, 7), To: day(12, 7)},
		"reversed":      {From: day(12, 8), To: day(12, 7), Now: morning},
		"too many days": {From: day(12, 1), To: day(12, 1).AddDate(0, 0, MaxWindowDays), Now: morning},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := AvailableStarts(c, in)
			require.ErrorIs(t, err, ErrInvalidWindow)
		})
	}

	report, err := AvailableStarts(c, StartsInput{From: day(12, 1), To: day(12, 1).AddDate(0, 0, MaxWindowDays-1), Now: morning})
	require.NoError(t, err)
	assert.Len(t, report.Current.Days, MaxWindowDays)
}

// TestAvailableStartsMatchesExhaustiveSearch compares the start count with a
// brute-force search over every seat assignment, for every roster of three
// players drawn from these eligibilities on a C, LW, W, Util league.
func TestAvailableStartsMatchesExhaustiveSearch(t *testing.T) {
	snapshot := testSnapshot()
	slots := []draft.RosterSlot{{Position: "C", Count: 1}, {Position: "LW", Count: 1}, {Position: "W", Count: 1}, {Position: "Util", Count: 1}}
	snapshot.Rules.RosterSlots = append(slices.Clone(slots), draft.RosterSlot{Position: "BN", Count: 3})
	c := ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	eligibilities := [][]string{{"C"}, {"LW"}, {"RW"}, {"D"}, {"G"}, {"C", "LW"}, {"LW", "RW"}}
	var seats []string
	for _, slot := range slots {
		seats = append(seats, slot.Position)
	}
	for a := range eligibilities {
		for b := range eligibilities {
			for e := range eligibilities {
				players := [][]string{eligibilities[a], eligibilities[b], eligibilities[e]}
				roster := []RosterPlayer{skater(1, "BN", players[0]...), skater(2, "BN", players[1]...), skater(3, "BN", players[2]...)}

				got := oneDay(t, c, StartsInput{Roster: roster, Games: gamesFor(day(12, 7), eveningUTCHour, 1, 2, 3)})

				assert.Equal(t, bruteForceStarts(seats, players, 0, make([]bool, len(seats))), got.Starts, "%v", players)
			}
		}
	}
}

// bruteForceStarts tries every seat (or the bench) for each player from i on.
func bruteForceStarts(seats []string, players [][]string, i int, taken []bool) int {
	if i == len(players) {
		return 0
	}
	best := bruteForceStarts(seats, players, i+1, taken)
	for s, seat := range seats {
		if taken[s] || !draft.SlotAccepts(seat, players[i]) {
			continue
		}
		taken[s] = true
		best = max(best, 1+bruteForceStarts(seats, players, i+1, taken))
		taken[s] = false
	}
	return best
}

func dailyStarts(w Window) []int {
	var starts []int
	for _, d := range w.Days {
		starts = append(starts, d.Starts)
	}
	return starts
}
