package matchupodds

import (
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
)

// WeekSource says where the matchup's week came from.
type WeekSource string

// Week sources: the imported matchup covering today, or the request.
const (
	WeekImported  WeekSource = "imported"
	WeekRequested WeekSource = "requested"
)

// TeamReport is one side of the report.
type TeamReport struct {
	TeamID int
	Name   string
	// Current are the week-to-date totals through Report.CurrentThrough.
	Current Totals
	// MissingRosterDays are days of the week so far with no imported roster
	// of the team: its starters' production of those days is not counted.
	MissingRosterDays []time.Time
	// UnmatchedActive counts starting-slot players of the week so far with
	// no NHL match, whose production is not counted.
	UnmatchedActive int
	// RosterDate is the imported roster the rest of the week is played
	// with; zero when no day is left.
	RosterDate time.Time
	Schedule   planner.ScheduleCoverage
	// Lineups are the daily lineups of the rest of the week.
	Lineups []Lineup
}

// Lineup is one day's lineup: the Yahoo IDs of the players whose games
// count.
type Lineup struct {
	Date    time.Time
	Started []int
}

// Warning is one reason to doubt the odds, with a stable code.
type Warning struct {
	Code    string
	Message string
}

// Warning codes.
const (
	WarnMissingDayImports  = "nhl_days_missing"
	WarnUnfinishedGames    = "unfinished_games"
	WarnMissingRosterDays  = "roster_days_missing"
	WarnUnmatchedActive    = "unmatched_active_players"
	WarnRosterStale        = "roster_stale"
	WarnScheduleMissing    = "schedule_missing"
	WarnUnforecastStarts   = "unforecast_starts"
	WarnUnmatchedStarts    = "unmatched_starts"
	WarnGoalieMinimum      = "goalie_minimum_unstated"
	WarnForecastSparse     = "sparse_forecast"
	warnDatesShown         = 7
	warnStartsShown        = 10
	dateLayout             = time.DateOnly
	sparseStartsAssumption = "a starter with few games this season (forecast.Config.SparseGames) leans on his projection or his position's cohort"
)

// Assumptions every report states.
var Assumptions = []string{
	"week-to-date totals are rebuilt from the imported daily rosters (players in a starting slot) and final NHL box scores, not read from Yahoo's scoreboard",
	"today's games are all forecast, even one already started or over; the forecast's cutoff is the start of today",
	"the rest of the week is played with the latest imported roster: no add, drop or pending claim; each day's lineup seats the players with a game by forecast value, keeping players locked by a started game",
	"a start counts the player's simulated line in his club's game; a skater who does not dress and a goalie who does not start add nothing, and a goalie appearance is a start (relief appearances are not forecast)",
	fmt.Sprintf("ratio categories are ratios of the week's summed components and two teams tie when Yahoo's displayed values are equal (SV%% to %d decimals, GAA to %d)", SavePercentageDecimals, GoalsAgainstAverageDecimals),
	"a team below the goalie minimum cannot win a goalie category: the other team takes it, and when both are below it is a tie",
	"a ratio a team has no denominator for loses to a defined one; two undefined ratios tie",
}

// Report is a team's simulated matchup week.
type Report struct {
	Season, LeagueID int
	LeagueKey        string
	Rules            Rules
	Now              time.Time
	// Today is the current fantasy day: the forecast's cutoff and the first
	// day still to play.
	Today              time.Time
	Week               int
	WeekSource         WeekSource
	WeekStart, WeekEnd time.Time
	// CurrentThrough is the last day of the week-to-date totals; zero when
	// the week starts today or later.
	CurrentThrough time.Time
	// MissingDayImports are days of the week so far with no recorded NHL
	// day import and no imported game; UnfinishedGames the week's games so
	// far that are not final.
	MissingDayImports []time.Time
	UnfinishedGames   []int64
	Teams             [2]TeamReport
	// Players names the rostered players by Yahoo ID.
	Players map[int]string
	Draws   int
	Seed    uint64
	// Forecast is the forecast's coverage; zero when no game is left.
	Forecast       forecast.Coverage
	SparseStarters []int
	Odds           Odds
	Warnings       []Warning
}

// Remaining reports whether any day of the week is left to play.
func (r Report) Remaining() bool {
	return !r.Today.After(r.WeekEnd)
}

// Name returns a rostered player's name, else his Yahoo ID.
func (r Report) Name(yahooPlayerID int) string {
	if name, ok := r.Players[yahooPlayerID]; ok && name != "" {
		return name
	}
	return fmt.Sprintf("Yahoo player %d", yahooPlayerID)
}

func (r Report) warnings() []Warning {
	var out []Warning
	add := func(code, format string, args ...any) {
		out = append(out, Warning{Code: code, Message: fmt.Sprintf(format, args...)})
	}
	if len(r.MissingDayImports) > 0 {
		add(WarnMissingDayImports, "NHL days with no recorded import and no imported game, any games they had not counted: %s", dates(r.MissingDayImports))
	}
	if len(r.UnfinishedGames) > 0 {
		add(WarnUnfinishedGames, "%d game(s) of the week so far are not final, their box scores not counted", len(r.UnfinishedGames))
	}
	if r.Rules.HasGoalieCategory() && !r.Rules.MinGoalieGames.Stated {
		add(WarnGoalieMinimum, "the league's goalie minimum is not stated: goalie categories are compared without one")
	}
	if len(r.SparseStarters) > 0 {
		add(WarnForecastSparse, "%d starter(s) have few games this season: %s", len(r.SparseStarters), sparseStartsAssumption)
	}
	for t, team := range r.Teams {
		r.teamWarnings(t, team, add)
	}
	return out
}

func (r Report) teamWarnings(t int, team TeamReport, add func(code, format string, args ...any)) {
	label := r.teamLabel(t)
	if len(team.MissingRosterDays) > 0 {
		add(WarnMissingRosterDays, "%s has no imported roster on %s: its production those days is not counted", label, dates(team.MissingRosterDays))
	}
	if team.UnmatchedActive > 0 {
		add(WarnUnmatchedActive, "%s started %d player-day(s) with no NHL match, not counted", label, team.UnmatchedActive)
	}
	if r.Remaining() && !team.RosterDate.IsZero() && team.RosterDate.Before(r.Today) {
		add(WarnRosterStale, "%s's latest imported roster is from %s", label, team.RosterDate.Format(dateLayout))
	}
	if len(team.Schedule.MissingClubs) > 0 {
		add(WarnScheduleMissing, "%s: %d NHL club(s) have no cached schedule, only their imported games count", label, len(team.Schedule.MissingClubs))
	}
	unmatched, unforecast := splitUnmatched(r.Odds.Coverage[t].UnforecastStarts)
	if len(unmatched) > 0 {
		add(WarnUnmatchedStarts, "%s has %d start(s) of players with no NHL match, counted as nothing: %s", label, len(unmatched), r.startNames(unmatched))
	}
	if len(unforecast) > 0 {
		add(WarnUnforecastStarts, "%s has %d start(s) the forecast cannot play, counted as nothing: %s", label, len(unforecast), r.startNames(unforecast))
	}
}

// splitUnmatched separates the starts of players with no NHL match from the
// starts of matched players the forecast has no draws for.
func splitUnmatched(starts []Start) (unmatched, unforecast []Start) {
	for _, s := range starts {
		if s.NHLPlayerID == 0 {
			unmatched = append(unmatched, s)
		} else {
			unforecast = append(unforecast, s)
		}
	}
	return unmatched, unforecast
}

// startNames lists the first warnStartsShown starts by player and date.
func (r Report) startNames(starts []Start) string {
	names := make([]string, 0, min(len(starts), warnStartsShown))
	for _, s := range starts[:min(len(starts), warnStartsShown)] {
		names = append(names, fmt.Sprintf("%s %s", r.Name(s.YahooPlayerID), s.Date.Format(dateLayout)))
	}
	return strings.Join(names, ", ")
}

func dates(days []time.Time) string {
	shown := make([]string, 0, min(len(days), warnDatesShown))
	for _, day := range days[:min(len(days), warnDatesShown)] {
		shown = append(shown, day.Format(dateLayout))
	}
	text := strings.Join(shown, ", ")
	if len(days) > warnDatesShown {
		text += fmt.Sprintf(" and %d more", len(days)-warnDatesShown)
	}
	return text
}
