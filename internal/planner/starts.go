package planner

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
)

// MaxWindowDays bounds the days one AvailableStarts call covers.
const MaxWindowDays = 14

// ErrInvalidWindow means the requested days or clock are unusable.
var ErrInvalidWindow = errors.New("invalid planning window")

// RosterPlayer is one player of the team's roster.
type RosterPlayer struct {
	YahooPlayerID     int
	Name              string
	EligiblePositions []string
	// Slot is the roster slot the player holds (Yahoo selected_position).
	Slot         string
	Availability Availability
	// NHLTeamID is the player's current NHL club; 0 when the player has no
	// NHL match or club, so his games are unknown.
	NHLTeamID int64
}

// Game is one NHL game of the window.
type Game struct {
	ID         int64
	HomeTeamID int64
	AwayTeamID int64
	// Day is the game's fantasy day, at midnight UTC.
	Day time.Time
	// Start is the scheduled start; zero when unknown.
	Start time.Time
	// Playable is false for a postponed or cancelled game.
	Playable bool
}

// PendingClaim is a waiver claim of the team that has not processed yet.
type PendingClaim struct {
	Add RosterPlayer
	// DropYahooPlayerID is the player dropped when the claim wins; 0 for
	// none.
	DropYahooPlayerID int
	// ProcessDate is the fantasy day the claim processes
	// (Constraints.ClaimProcessDate).
	ProcessDate time.Time
}

// StartsInput is one team's roster over a window of fantasy days.
type StartsInput struct {
	// From and To are the first and last fantasy days, at midnight UTC.
	From, To time.Time
	// Now decides which games have started, so which slots are locked.
	Now    time.Time
	Roster []RosterPlayer
	Games  []Game
	Claims []PendingClaim
}

// DayStarts is how many games a roster can start on one fantasy day.
type DayStarts struct {
	Date time.Time
	// Starts counts starting-slot players with a playable game, at most
	// one per seat, the most any legal lineup reaches given the locks.
	Starts int
	// Locked counts the starts already fixed because the game started with
	// the player in a starting slot.
	Locked int
	// Assignments place every starting-seat holder: the starts, and a
	// player locked in a starting seat who cannot play (injured, out), who
	// keeps the seat but is not counted in Starts.
	Assignments []draft.SlotAssignment
	// Uncertain lists started players whose status is day-to-day or unknown.
	Uncertain []int
	// BenchedWithGame lists players with a game and a playable status that
	// no free starting seat could take (a congested day).
	BenchedWithGame []int
	// LockedOut lists players whose game started while they sat outside a
	// starting slot.
	LockedOut []int
	// Unavailable lists players with a game whose status keeps them out.
	Unavailable []int
	// InReserve lists players with a game who hold an IR, IR+ or NA slot.
	InReserve []int
	// Ineligible lists players with a game but no Yahoo base position.
	Ineligible []int
	// OpenSlots counts starting seats no player with a game fills.
	OpenSlots int
}

// Window is the starts of every day of a window.
type Window struct {
	Days            []DayStarts
	Starts          int
	UncertainStarts int
}

// StartsReport is the available starts of a team over a window.
type StartsReport struct {
	// Current is the roster as it stands, no pending claim applied.
	Current Window
	// IfClaimsWin applies every applicable pending claim from its process
	// date; nil when there is no applicable claim.
	IfClaimsWin *Window
	// Unscheduled lists roster players whose NHL club is unknown.
	Unscheduled []int
	// ClaimIssues explains each pending claim left out of IfClaimsWin.
	ClaimIssues []string
}

// AvailableStarts counts, for each fantasy day of the window, the most games
// the team's players can start in the league's starting slots, honoring the
// slots locked by games that started before in.Now. It fails with the
// constraints' blocking issues or an invalid window.
func AvailableStarts(c Constraints, in StartsInput) (StartsReport, error) {
	if err := c.Err(); err != nil {
		return StartsReport{}, err
	}
	days, err := windowDays(in)
	if err != nil {
		return StartsReport{}, err
	}
	report := StartsReport{Current: c.window(days, in, nil)}
	claims, issues := c.applicableClaims(in.Roster, in.Claims)
	report.ClaimIssues = issues
	if len(claims) > 0 {
		withClaims := c.window(days, in, claims)
		report.IfClaimsWin = &withClaims
	}
	for _, player := range rosterWithClaims(in.Roster, claims, in.To) {
		if player.NHLTeamID == 0 {
			report.Unscheduled = append(report.Unscheduled, player.YahooPlayerID)
		}
	}
	return report, nil
}

func windowDays(in StartsInput) ([]time.Time, error) {
	if in.Now.IsZero() {
		return nil, fmt.Errorf("%w: no current time", ErrInvalidWindow)
	}
	from, to := truncateDay(in.From), truncateDay(in.To)
	if to.Before(from) {
		return nil, fmt.Errorf("%w: %s is after %s", ErrInvalidWindow, from.Format(time.DateOnly), to.Format(time.DateOnly))
	}
	var days []time.Time
	for day := from; !day.After(to); day = day.AddDate(0, 0, 1) {
		if len(days) == MaxWindowDays {
			return nil, fmt.Errorf("%w: more than %d days", ErrInvalidWindow, MaxWindowDays)
		}
		days = append(days, day)
	}
	return days, nil
}

func (c Constraints) window(days []time.Time, in StartsInput, claims []PendingClaim) Window {
	var w Window
	for _, day := range days {
		result := c.dayStarts(day, in.Now, rosterWithClaims(in.Roster, claims, day), in.Games)
		w.Days = append(w.Days, result)
		w.Starts += result.Starts
		w.UncertainStarts += len(result.Uncertain)
	}
	return w
}

// rosterWithClaims returns the roster on day with every claim processed by
// then: the dropped player leaves, the claimed one joins the bench.
func rosterWithClaims(roster []RosterPlayer, claims []PendingClaim, day time.Time) []RosterPlayer {
	players := slices.Clone(roster)
	for _, claim := range claims {
		if truncateDay(claim.ProcessDate).After(day) {
			continue
		}
		players = slices.DeleteFunc(players, func(p RosterPlayer) bool { return p.YahooPlayerID == claim.DropYahooPlayerID })
		added := claim.Add
		added.Slot = draft.SlotBench
		players = append(players, added)
	}
	return players
}
