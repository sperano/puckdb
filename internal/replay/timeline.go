// Package replay normalizes one game's recorded play-by-play events and
// shift chart into a bounded timeline for the 2D game replay: periods with
// their clock bounds, events in one total order, each player's on-ice
// intervals, the on-ice segments between line changes, the shootout, and
// the explicit gaps and data issues behind them. It never invents movement:
// an event's location is the recorded coordinate or nothing.
//
// Build is pure (rows in, timeline out); PGStore.Load reads one game's rows
// in one snapshot. See wiki puckdb/replay-timeline.md for the audit behind
// each rule.
package replay

// PeriodType is a period's kind, as the play by play names it.
type PeriodType string

// Period types.
const (
	PeriodRegulation PeriodType = "REG"
	PeriodOvertime   PeriodType = "OT"
	PeriodShootout   PeriodType = "SO"
)

// Role is a player's role on the shift's club, from the box score.
type Role string

// Roles.
const (
	RoleSkater Role = "skater"
	RoleGoalie Role = "goalie"
	// RoleUnknown is a shift whose player has no box-score row on its club;
	// such shifts are dropped with an IssueShiftPlayerNotInBoxScore.
	RoleUnknown Role = "unknown"
)

// HighlightStatus says whether a goal has a highlight clip.
type HighlightStatus string

// Highlight statuses.
const (
	HighlightNotApplicable HighlightStatus = "not_applicable" // not a goal
	HighlightAvailable     HighlightStatus = "available"
	HighlightUnavailable   HighlightStatus = "unavailable"
)

// Timeline is one game's normalized replay timeline. Every time in it is
// inside its period's [0, End] bounds, and GameSecond runs from 0 at the
// opening faceoff to Duration at the end of the last timed period; the
// shootout, untimed, sits at Duration.
type Timeline struct {
	Game     Game       `json:"game"`
	Periods  []Period   `json:"periods"`
	Duration int32      `json:"duration"`
	Events   []Event    `json:"events"`
	Shifts   []Shift    `json:"shifts"`
	Segments []Segment  `json:"segments"`
	Shootout []Attempt  `json:"shootout"`
	Final    FinalScore `json:"final"`
	Gaps     []Gap      `json:"gaps"`
	Issues   []Issue    `json:"issues"`
	Coverage Coverage   `json:"coverage"`
}

// Period is one period of the game. Start is its offset in game seconds;
// End its last second of play (the period-end event's clock, so an overtime
// decided by a goal ends at the goal), Length its nominal length. A
// shootout has Length and End 0.
type Period struct {
	Number     int32      `json:"number"`
	Type       PeriodType `json:"type"`
	Start      int32      `json:"start"`
	End        int32      `json:"end"`
	Length     int32      `json:"length"`
	ShiftChart bool       `json:"shiftChart"`
}

// Event is one play-by-play event placed on the timeline.
type Event struct {
	// Seq is the event's position in the timeline's total order: period,
	// clock, the feed's sort order, then event ID.
	Seq        int        `json:"seq"`
	EventID    int64      `json:"eventId"`
	SortOrder  int32      `json:"sortOrder"`
	Period     int32      `json:"period"`
	PeriodType PeriodType `json:"periodType"`
	Clock      int32      `json:"clock"` // seconds elapsed in the period; 0 in a shootout
	GameSecond int32      `json:"gameSecond"`
	Type       string     `json:"type"`
	TeamID     *int64     `json:"teamId"` // the event owner's club
	Location   *Location  `json:"location"`
	Situation  *Situation `json:"situation"`
	Players    []Player   `json:"players"`
	// Score is the score after the event, counted from the goal events of
	// timed periods; a shootout goal leaves it unchanged (see FinalScore).
	Score           Score           `json:"score"`
	ShotType        string          `json:"shotType,omitempty"`
	Penalty         *Penalty        `json:"penalty,omitempty"`
	Reason          string          `json:"reason,omitempty"`
	Highlight       HighlightStatus `json:"highlight"`
	HighlightURL    string          `json:"highlightUrl,omitempty"`
	HighlightClipID *int64          `json:"highlightClipId,omitempty"`
	// Segment indexes Timeline.Segments: the players on ice when the event
	// happened, or -1 when no segment covers it (shootout, missing shift
	// chart). See segmentFor for the boundary rule.
	Segment int `json:"segment"`
}

// Location is a recorded event coordinate in feet from center ice (x in
// [-100, 100], y in [-42, 42]) and the zone from the owner's view.
type Location struct {
	X    int32  `json:"x"`
	Y    int32  `json:"y"`
	Zone string `json:"zone,omitempty"`
}

// Situation decodes a situation code: goalies and skaters on ice per club.
type Situation struct {
	Code        int32 `json:"code"`
	AwayGoalie  int32 `json:"awayGoalie"`
	AwaySkaters int32 `json:"awaySkaters"`
	HomeSkaters int32 `json:"homeSkaters"`
	HomeGoalie  int32 `json:"homeGoalie"`
}

// Player is one player an event names, with the part they played.
type Player struct {
	PlayerID int64  `json:"playerId"`
	Role     string `json:"role"`
}

// Penalty is a penalty event's call.
type Penalty struct {
	TypeCode string `json:"typeCode"`
	DescKey  string `json:"descKey"`
	Minutes  int32  `json:"minutes"`
}

// Score is a home and away count.
type Score struct {
	Home int32 `json:"home"`
	Away int32 `json:"away"`
}

// FinalScore is the game's result as the timeline derives it, compared
// with the stored game score: timed goals, plus one for the shootout
// winner. Derived is nil for a game without play by play (nothing to
// derive from; the gaps say so). Recorded is the stored score; Matches
// says whether Derived is known and equal to it.
type FinalScore struct {
	Derived  *Score `json:"derived"`
	Recorded Score  `json:"recorded"`
	Shootout Score  `json:"shootout"` // shootout goals per club
	Matches  bool   `json:"matches"`
}

// Shift is one player's normalized on-ice interval, [Start, End) seconds
// elapsed in the period, after duplicates and overlaps were merged.
type Shift struct {
	PlayerID int64 `json:"playerId"`
	TeamID   int64 `json:"teamId"`
	Role     Role  `json:"role"`
	Period   int32 `json:"period"`
	Start    int32 `json:"start"`
	End      int32 `json:"end"`
}

// Segment is a stretch of one period, [Start, End), during which nobody
// went on or off the ice in the shift chart.
type Segment struct {
	Period int32 `json:"period"`
	Start  int32 `json:"start"`
	End    int32 `json:"end"`
	Home   OnIce `json:"home"`
	Away   OnIce `json:"away"`
}

// OnIce is one club's players on the ice during a segment, by player ID.
type OnIce struct {
	Skaters []int64 `json:"skaters"`
	Goalies []int64 `json:"goalies"`
}

// Attempt is one shootout attempt, in shooting order.
type Attempt struct {
	Sequence   int32  `json:"sequence"`
	PlayerID   int64  `json:"playerId"`
	TeamID     int64  `json:"teamId"`
	ShotType   string `json:"shotType"`
	Goal       bool   `json:"goal"`
	GameWinner bool   `json:"gameWinner"`
}

// GapKind names what is missing over a gap.
type GapKind string

// Gap kinds.
const (
	// GapNoPlayByPlay: the game has no play-by-play event at all.
	GapNoPlayByPlay GapKind = "no_play_by_play"
	// GapNoShiftChart: a timed period has no usable shift (the whole chart
	// missing, or only that period).
	GapNoShiftChart GapKind = "no_shift_chart"
	// GapClubOffIce: inside a period with shifts, a club has nobody on the
	// ice in the chart.
	GapClubOffIce GapKind = "club_off_ice"
)

// Gap is a stretch of a period where the timeline has no data of one kind.
// TeamID is set for GapClubOffIce only.
type Gap struct {
	Kind   GapKind `json:"kind"`
	Period int32   `json:"period"`
	Start  int32   `json:"start"`
	End    int32   `json:"end"`
	TeamID *int64  `json:"teamId,omitempty"`
}

// Coverage counts what the timeline holds, so a replay can state it.
type Coverage struct {
	Events          int   `json:"events"`
	LocatableEvents int   `json:"locatableEvents"` // events of a type that carries a location
	LocatedEvents   int   `json:"locatedEvents"`
	Goals           int   `json:"goals"`
	GoalHighlights  int   `json:"goalHighlights"`
	Shifts          int   `json:"shifts"`
	TimedSeconds    int32 `json:"timedSeconds"`
	// OnIceSeconds is the time of timed periods during which both clubs
	// have someone on the ice in the shift chart.
	OnIceSeconds int32 `json:"onIceSeconds"`
}
