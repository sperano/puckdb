package planner

// Availability is a player's playing status, normalized from Yahoo's.
type Availability string

const (
	// AvailableHealthy players carry no Yahoo status.
	AvailableHealthy Availability = "healthy"
	// AvailableDayToDay players (DTD) may play; their starts are uncertain.
	AvailableDayToDay Availability = "day_to_day"
	// AvailableOut players (O) will not play.
	AvailableOut Availability = "out"
	// AvailableInjuredReserve players (IR, IR-LT, IR-NR) will not play.
	AvailableInjuredReserve Availability = "injured_reserve"
	// AvailableNotActive players (NA: minors, not on an NHL roster) will
	// not play.
	AvailableNotActive Availability = "not_active"
	// AvailableSuspended players (SUSP) will not play.
	AvailableSuspended Availability = "suspended"
	// AvailableUnknown is a status the planner does not know, or no status
	// data at all; such a start is uncertain, never assumed healthy.
	AvailableUnknown Availability = "unknown"
)

// yahooStatuses maps Yahoo player status codes to availability; the empty
// code is a player Yahoo lists with no status.
var yahooStatuses = map[string]Availability{
	"":      AvailableHealthy,
	"DTD":   AvailableDayToDay,
	"O":     AvailableOut,
	"IR":    AvailableInjuredReserve,
	"IR-LT": AvailableInjuredReserve,
	"IR-NR": AvailableInjuredReserve,
	"NA":    AvailableNotActive,
	"SUSP":  AvailableSuspended,
}

// AvailabilityFromYahoo normalizes a Yahoo status code. known is false when
// Yahoo gave no status data for the player (a NULL column), which is
// unknown, not healthy.
func AvailabilityFromYahoo(status string, known bool) Availability {
	if !known {
		return AvailableUnknown
	}
	if availability, ok := yahooStatuses[status]; ok {
		return availability
	}
	return AvailableUnknown
}

// CanPlay reports whether a player with this availability may play a game.
func (a Availability) CanPlay() bool {
	switch a {
	case AvailableHealthy, AvailableDayToDay, AvailableUnknown:
		return true
	default:
		return false
	}
}

// Uncertain reports whether a playable status is not confirmed healthy.
func (a Availability) Uncertain() bool {
	return a == AvailableDayToDay || a == AvailableUnknown
}
