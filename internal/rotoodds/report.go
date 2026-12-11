package rotoodds

import (
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/planner"
)

// TeamReport is one team of the report.
type TeamReport struct {
	TeamID int
	Name   string
	// Current are the season-to-date totals through Report.CurrentThrough,
	// counted under the games limits; Used the games counted per position.
	Current matchupodds.Totals
	Used    map[string]int64
	// LostGames counts the games played so far at positions whose limit was
	// already reached, which count nothing.
	LostGames int64
	// MissingRosterDays are days of the season so far with no imported
	// roster of the team: its starters' production of those days is not
	// counted.
	MissingRosterDays []time.Time
	// UnmatchedActive counts starting-slot player-days so far with no NHL
	// match, whose production is not counted.
	UnmatchedActive int
	// RosterDate is the imported roster the rest of the season is played
	// with; zero when the season is over.
	RosterDate time.Time
	Schedule   planner.ScheduleCoverage
}

// Warning is one reason to doubt the odds, with a stable code.
type Warning struct {
	Code    string
	Message string
}

// Warning codes.
const (
	WarnMissingDayImports = "nhl_days_missing"
	WarnUnfinishedGames   = "unfinished_games"
	WarnMissingRosterDays = "roster_days_missing"
	WarnUnmatchedActive   = "unmatched_active_players"
	WarnRosterStale       = "roster_stale"
	WarnScheduleMissing   = "schedule_missing"
	WarnUnforecastStarts  = "unforecast_starts"
	WarnUnmatchedStarts   = "unmatched_starts"
	WarnForecastSparse    = "sparse_forecast"
	WarnGamesLimit        = "games_limit_unstated"
	WarnNoStarts          = "no_starts_left"
	warnDatesShown        = 7
	warnStartsShown       = 10
	dateLayout            = time.DateOnly
)

// Assumptions every report states.
var Assumptions = []string{
	"season-to-date totals are rebuilt from the imported daily rosters (players in a starting slot) and final NHL box scores, not read from Yahoo's standings",
	"today's games are all forecast, even one already started or over; the forecast's cutoff is the start of today",
	"every team plays the rest of the season with its latest imported roster: no add, drop, trade or claim; each day's lineup seats the players with a game by forecast value, keeping players locked by a started game, and ignores the games limits (no manager benches to save games)",
	"a start counts the player's simulated line in his club's game; a skater who does not dress and a goalie who does not start add nothing, and a goalie appearance is a start (relief appearances are not forecast)",
	"a category gives the best team as many points as there are teams and the worst 1; tied teams share the average of their places' points (Yahoo); overall ties are not broken and share their places",
	fmt.Sprintf("ratio categories are ratios of the season's summed components and teams tie when Yahoo's displayed values are equal (SV%% to %d decimals, GAA to %d); a ratio without a denominator ranks last", matchupodds.SavePercentageDecimals, matchupodds.GoalsAgainstAverageDecimals),
	"the games limit is per position, its per-slot maximum times the position's starting slots; a start counts while its position had games left at the start of the day, so the whole day the limit is reached counts (Yahoo), and a game is counted when the player played in it",
	"leverage is the expected roto points gained (lost) if the team's final value were one average standings gap better (worse), the gap being (best - worst) / (teams - 1) in the same draw",
}

// Report is a league's simulated final standings.
type Report struct {
	Season, LeagueID int
	LeagueKey        string
	LeagueName       string
	Rules            Rules
	Now              time.Time
	// Today is the current fantasy day: the forecast's cutoff and the first
	// day still to play.
	Today                  time.Time
	SeasonStart, SeasonEnd time.Time
	// CurrentThrough is the last day of the season-to-date totals; zero
	// before the season's first day has been played.
	CurrentThrough time.Time
	// MissingDayImports are days of the season so far with no recorded NHL
	// day import and no imported game; UnfinishedGames the season's games
	// so far that are not final.
	MissingDayImports []time.Time
	UnfinishedGames   []int64
	Teams             []TeamReport
	// Players names the rostered players by Yahoo ID.
	Players map[int]string
	Draws   int
	Seed    uint64
	// Forecast is the outcome forecast's coverage; zero when the season is
	// over.
	Forecast       forecast.Coverage
	SparseStarters []int
	Odds           Odds
	Warnings       []Warning
}

// Remaining reports whether any day of the season is left to play.
func (r Report) Remaining() bool {
	return !r.Today.After(r.SeasonEnd)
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
		add(WarnUnfinishedGames, "%d game(s) of the season so far are not final, their box scores not counted", len(r.UnfinishedGames))
	}
	if r.Rules.GamesLimit.Source == LimitUnstated {
		add(WarnGamesLimit, "the imported settings state no games-played limit (%s): the season is simulated without one; pass the league's limit to apply it", MaxGamesSetting)
	}
	if r.Remaining() && r.Odds.Settled {
		add(WarnNoStarts, "days are left to %s but no team has a start: no playable game of a rostered player's club is known past the cutoff (no cached schedule, and no imported future game); the standings are the current ones", r.SeasonEnd.Format(dateLayout))
	}
	if len(r.SparseStarters) > 0 {
		add(WarnForecastSparse, "%d starter(s) have few games this season: their forecast leans on the projection or their position's cohort", len(r.SparseStarters))
	}
	for t, team := range r.Teams {
		r.teamWarnings(t, team, add)
	}
	return out
}

func (r Report) teamWarnings(t int, team TeamReport, add func(code, format string, args ...any)) {
	if len(team.MissingRosterDays) > 0 {
		add(WarnMissingRosterDays, "%s has no imported roster on %s: its production those days is not counted", team.Name, dates(team.MissingRosterDays))
	}
	if team.UnmatchedActive > 0 {
		add(WarnUnmatchedActive, "%s started %d player-day(s) with no NHL match, not counted", team.Name, team.UnmatchedActive)
	}
	if r.Remaining() && !team.RosterDate.IsZero() && team.RosterDate.Before(r.Today) {
		add(WarnRosterStale, "%s's latest imported roster is from %s", team.Name, team.RosterDate.Format(dateLayout))
	}
	if len(team.Schedule.MissingClubs) > 0 {
		add(WarnScheduleMissing, "%s: %d NHL club(s) have no cached schedule, only their imported games count", team.Name, len(team.Schedule.MissingClubs))
	}
	if t >= len(r.Odds.Teams) {
		return
	}
	var unmatched, unforecast []Start
	for _, s := range r.Odds.Teams[t].Coverage.UnforecastStarts {
		if s.NHLPlayerID == 0 {
			unmatched = append(unmatched, s)
		} else {
			unforecast = append(unforecast, s)
		}
	}
	if len(unmatched) > 0 {
		add(WarnUnmatchedStarts, "%s has %d start(s) of players with no NHL match, counted as nothing: %s", team.Name, len(unmatched), r.startNames(unmatched))
	}
	if len(unforecast) > 0 {
		add(WarnUnforecastStarts, "%s has %d start(s) the forecast cannot play, counted as nothing: %s", team.Name, len(unforecast), r.startNames(unforecast))
	}
}

// startNames lists the first warnStartsShown starts by player and date.
func (r Report) startNames(starts []Start) string {
	names := make([]string, 0, min(len(starts), warnStartsShown))
	for _, s := range starts[:min(len(starts), warnStartsShown)] {
		names = append(names, fmt.Sprintf("%s %s", r.Name(s.YahooPlayerID), s.Date.Format(dateLayout)))
	}
	text := strings.Join(names, ", ")
	if len(starts) > warnStartsShown {
		text += fmt.Sprintf(" and %d more", len(starts)-warnStartsShown)
	}
	return text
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
