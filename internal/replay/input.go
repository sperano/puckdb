package replay

// Input is one game's rows as stored, the input of Build. Clock strings are
// "MM:SS" elapsed in the period, as the shift chart and play by play store
// them; optional columns are nil when NULL.
type Input struct {
	Game       Game
	Events     []RawEvent
	Shifts     []RawShift // regular shifts (type 517) only
	Highlights []RawHighlight
	Shootout   []Attempt
}

// Game is the stored game header.
type Game struct {
	ID       int64  `json:"id"`
	Season   int32  `json:"season"`
	GameType string `json:"gameType"` // regular_season, playoffs, ...
	Date     string `json:"date"`     // YYYY-MM-DD
	State    string `json:"state"`    // FUT, LIVE, FINAL, OFF, ...
	// LastPeriod and LastPeriodType are the stored period the game was in
	// at its last update (its last period once final).
	LastPeriod           int32      `json:"lastPeriod"`
	LastPeriodType       PeriodType `json:"lastPeriodType"`
	MaxRegulationPeriods int32      `json:"maxRegulationPeriods"`
	HomeTeamID           int64      `json:"homeTeamId"`
	AwayTeamID           int64      `json:"awayTeamId"`
	HomeScore            int32      `json:"homeScore"`
	AwayScore            int32      `json:"awayScore"`
}

// IsFinal reports whether the game is over (FINAL or OFF).
func (g Game) IsFinal() bool { return g.State == "FINAL" || g.State == "OFF" }

// IsPlayoff reports whether the game is a playoff game (20-minute
// overtimes, no shootout).
func (g Game) IsPlayoff() bool { return g.GameType == "playoffs" }

// RawEvent is one stored play_events row.
type RawEvent struct {
	EventID     int64
	Period      int32
	PeriodType  PeriodType
	Clock       string // time_in_period
	Situation   *int32
	Type        string
	SortOrder   int32
	X, Y        *int32
	Zone        string
	OwnerTeamID *int64
	ShotType    string
	// Players named by the event, keyed by their column's role (shooter,
	// goalie, blocker, scorer, assist1, assist2, committedBy, drawnBy,
	// hitter, hittee, winner, loser, player).
	Players         []Player
	AwayScore       *int32
	HomeScore       *int32
	HighlightClipID *int64
	HighlightURL    string
	PenaltyTypeCode string
	PenaltyDescKey  string
	PenaltyMinutes  *int32
	Reason          string // a stoppage's reason ("chlg-hm-off-side", ...)
}

// RawShift is one stored regular shift with its player's box-score role.
type RawShift struct {
	ID       int64
	PlayerID int64
	TeamID   int64
	Role     Role
	Period   int32
	Start    string
	End      string
}

// RawHighlight is one stored goal_highlights row.
type RawHighlight struct {
	EventID  int64
	PlayerID int64
	Period   int32
	Clock    string
	ClipID   *int64
	URL      string
}

// IssueKind names a data problem the timeline worked around.
type IssueKind string

// Issue kinds. Each says what Build did with the row.
const (
	// IssueEventClockInvalid: an event whose clock does not parse; dropped.
	IssueEventClockInvalid IssueKind = "event_clock_invalid"
	// IssueEventPeriodUnknown: an event whose period is not in the
	// timeline; dropped.
	IssueEventPeriodUnknown IssueKind = "event_period_unknown"
	// IssueEventOutsidePeriod: an event clocked after its period's end;
	// dropped.
	IssueEventOutsidePeriod IssueKind = "event_outside_period"
	// IssueMissingCoordinates: an event of a located type without x/y; kept
	// without a location.
	IssueMissingCoordinates IssueKind = "missing_coordinates"
	// IssueCoordinatesOffRink: x/y outside the rink; kept without a
	// location.
	IssueCoordinatesOffRink IssueKind = "coordinates_off_rink"
	// IssueSortOrderConflict: the feed's sort order runs against the clock;
	// the clock wins.
	IssueSortOrderConflict IssueKind = "sort_order_conflict"
	// IssueEventScoreMismatch: a goal's stored running score differs from
	// the count of goal events up to it (a goal added or removed by a
	// later correction); the count wins.
	IssueEventScoreMismatch IssueKind = "event_score_mismatch"
	// IssueGoalWithoutTeam: a timed goal without an owner club; not
	// counted in the score.
	IssueGoalWithoutTeam IssueKind = "goal_without_team"
	// IssueFinalScoreMismatch: the derived final score differs from the
	// stored one.
	IssueFinalScoreMismatch IssueKind = "final_score_mismatch"
	// IssueShootoutMismatch: the shootout attempts and the play by play's
	// shootout shots disagree in number.
	IssueShootoutMismatch IssueKind = "shootout_mismatch"
	// IssuePeriodEndMissing: a timed period without a period-end event; its
	// end is the nominal length, or its last event for a game's final
	// overtime.
	IssuePeriodEndMissing IssueKind = "period_end_missing"
	// IssueHighlightWithoutGoal: a goal_highlights row with no placed goal
	// event (none in the play by play, or one Build dropped, which the
	// detail names); ignored.
	IssueHighlightWithoutGoal IssueKind = "highlight_without_goal"
	// IssueHighlightConflict: the play by play and goal_highlights name
	// different clips for one goal; the play by play's clip is kept when it
	// has a URL, else the goal_highlights one (the detail says which).
	IssueHighlightConflict IssueKind = "highlight_conflict"
	// IssueShiftClockInvalid: a shift whose clocks do not parse or that has
	// no length; dropped.
	IssueShiftClockInvalid IssueKind = "shift_clock_invalid"
	// IssueShiftOutsidePeriod: a shift in a period not in the timeline (or
	// the shootout); dropped.
	IssueShiftOutsidePeriod IssueKind = "shift_outside_period"
	// IssueShiftClamped: a shift ending after its period's end; cut there.
	IssueShiftClamped IssueKind = "shift_clamped"
	// IssueShiftPlayerNotInBoxScore: a shift of a player with no box-score
	// row on its club; dropped.
	IssueShiftPlayerNotInBoxScore IssueKind = "shift_player_not_in_box_score"
	// IssueShiftForeignClub: a shift of a club that did not play; dropped.
	IssueShiftForeignClub IssueKind = "shift_foreign_club"
	// IssueDuplicateShift: a shift repeating another of the same player
	// exactly; counted once.
	IssueDuplicateShift IssueKind = "duplicate_shift"
	// IssueOverlappingShift: two shifts of one player overlapping (the
	// chart's correction kept both); merged into their union.
	IssueOverlappingShift IssueKind = "overlapping_shift"
	// IssueCrowdedIce: a segment where a club has more than one goalie or
	// more than six players; kept as recorded.
	IssueCrowdedIce IssueKind = "crowded_ice"
)

// Issue is one data problem, with the row it concerns.
type Issue struct {
	Kind     IssueKind `json:"kind"`
	Period   int32     `json:"period,omitempty"`
	EventID  int64     `json:"eventId,omitempty"`
	PlayerID int64     `json:"playerId,omitempty"`
	TeamID   int64     `json:"teamId,omitempty"`
	Detail   string    `json:"detail"`
}
