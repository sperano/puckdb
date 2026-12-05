package planner

import (
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
)

// dayPlayers sorts a day's roster players by what the lineup can do with
// them.
type dayPlayers struct {
	// fixed are players locked in a starting slot by their started game.
	fixed []RosterPlayer
	// candidates may still be placed in a free starting seat.
	candidates []RosterPlayer
	result     DayStarts
}

// dayStarts counts one day's starts: players locked in a starting slot keep
// their seat, and the free seats take the most remaining players with a
// game (a maximum matching on Yahoo eligibility, so a multi-position player
// moves to whichever seat lets the most players start).
func (c Constraints) dayStarts(day, now time.Time, roster []RosterPlayer, games []Game) DayStarts {
	sorted := c.sortDayPlayers(day, now, roster, gamesByTeam(day, games))
	result := sorted.result
	result.Date = day
	occupied := make(map[string]int)
	for _, player := range sorted.fixed {
		result.Assignments = append(result.Assignments, draft.SlotAssignment{
			Slot: player.Slot, Index: occupied[player.Slot], YahooPlayerID: player.YahooPlayerID,
		})
		occupied[player.Slot]++
		if player.Availability.CanPlay() {
			result.Starts++
			result.Locked++
			result.Uncertain = appendIfUncertain(result.Uncertain, player)
		}
	}
	free := freeSlots(c.StartingSlots, occupied)
	placement := draft.CheckRoster(free, draftPlayers(preferCertain(sorted.candidates)))
	byID := playersByID(sorted.candidates)
	for _, assignment := range placement.Assignments {
		assignment.Index += occupied[assignment.Slot]
		result.Assignments = append(result.Assignments, assignment)
		result.Starts++
		result.Uncertain = appendIfUncertain(result.Uncertain, byID[assignment.YahooPlayerID])
	}
	result.BenchedWithGame = playerIDs(placement.Unplaced)
	result.Ineligible = playerIDs(placement.Unresolved)
	for _, open := range placement.OpenSlots {
		result.OpenSlots += open
	}
	return result
}

// sortDayPlayers splits the roster players who have a playable game on day.
func (c Constraints) sortDayPlayers(day, now time.Time, roster []RosterPlayer, games map[int64]Game) dayPlayers {
	var sorted dayPlayers
	today := c.FantasyDay(now)
	for _, player := range roster {
		game, ok := games[player.NHLTeamID]
		if player.NHLTeamID == 0 || !ok {
			continue
		}
		id := player.YahooPlayerID
		locked := gameLocked(game, day, today, now)
		switch {
		case locked && c.isStarting(player.Slot):
			sorted.fixed = append(sorted.fixed, player)
		case isReserve(player.Slot):
			sorted.result.InReserve = append(sorted.result.InReserve, id)
		case !player.Availability.CanPlay():
			sorted.result.Unavailable = append(sorted.result.Unavailable, id)
		case locked:
			sorted.result.LockedOut = append(sorted.result.LockedOut, id)
		default:
			sorted.candidates = append(sorted.candidates, player)
		}
	}
	return sorted
}

// gameLocked reports whether a game has started by now. A game with no
// scheduled start counts as started once its fantasy day is over.
func gameLocked(game Game, day, today, now time.Time) bool {
	if game.Start.IsZero() {
		return day.Before(today)
	}
	return !now.Before(game.Start)
}

// gamesByTeam indexes the playable games of day by club.
func gamesByTeam(day time.Time, games []Game) map[int64]Game {
	byTeam := make(map[int64]Game)
	for _, game := range games {
		if !game.Playable || !truncateDay(game.Day).Equal(day) {
			continue
		}
		byTeam[game.HomeTeamID] = game
		byTeam[game.AwayTeamID] = game
	}
	return byTeam
}

func (c Constraints) isStarting(slot string) bool {
	return slices.ContainsFunc(c.StartingSlots, func(s draft.RosterSlot) bool { return s.Position == slot })
}

func isReserve(slot string) bool {
	return draft.RosterSlot{Position: slot}.Kind() == draft.SlotKindReserve
}

// freeSlots removes the seats locked players hold; a slot holding more
// locked players than its count has no free seat.
func freeSlots(slots []draft.RosterSlot, occupied map[string]int) []draft.RosterSlot {
	free := make([]draft.RosterSlot, 0, len(slots))
	for _, slot := range slots {
		slot.Count = max(slot.Count-occupied[slot.Position], 0)
		free = append(free, slot)
	}
	return free
}

// preferCertain orders confirmed-healthy players first, so a congested day
// benches the uncertain ones; the matching size does not depend on order.
func preferCertain(players []RosterPlayer) []RosterPlayer {
	ordered := slices.Clone(players)
	slices.SortStableFunc(ordered, func(a, b RosterPlayer) int {
		return boolOrder(a.Availability.Uncertain()) - boolOrder(b.Availability.Uncertain())
	})
	return ordered
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

func appendIfUncertain(ids []int, player RosterPlayer) []int {
	if player.Availability.Uncertain() {
		return append(ids, player.YahooPlayerID)
	}
	return ids
}

func draftPlayers(players []RosterPlayer) []draft.RosterPlayer {
	converted := make([]draft.RosterPlayer, 0, len(players))
	for _, player := range players {
		converted = append(converted, draft.RosterPlayer{
			YahooPlayerID: player.YahooPlayerID, Name: player.Name, EligiblePositions: player.EligiblePositions,
		})
	}
	return converted
}

func playersByID(players []RosterPlayer) map[int]RosterPlayer {
	byID := make(map[int]RosterPlayer, len(players))
	for _, player := range players {
		byID[player.YahooPlayerID] = player
	}
	return byID
}

func playerIDs(players []draft.RosterPlayer) []int {
	var ids []int
	for _, player := range players {
		ids = append(ids, player.YahooPlayerID)
	}
	return ids
}
