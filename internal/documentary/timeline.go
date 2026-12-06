// Package documentary reconstructs evidence-backed fantasy season narratives.
// Its timelines and descriptive turning points report what the database
// captured and leave gaps explicit; they never carry a roster or standings
// snapshot across dates.
package documentary

import (
	"fmt"
	"sort"
	"time"

	"github.com/sperano/puckdb/internal/resource"
)

const (
	SourceStandings   = "yahoo_standings"
	SourceRoster      = "yahoo_roster"
	SourceTransaction = "yahoo_transaction"
	SourceNHLGame     = "nhl_game"

	StateCaptured   = "captured"
	StatePartial    = "partial"
	StateMissing    = "missing"
	StateFinal      = "final"
	StateUnfinished = "unfinished"
	StateUndated    = "undated"
)

// League identifies the audited fantasy season and its inclusive date range.
type League struct {
	ID       int32
	Season   int32
	NumTeams int32
	Start    time.Time
	End      time.Time
}

// Capture is one stored row contributing to a date's snapshot.
type Capture struct {
	Date      time.Time
	TeamID    int32
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Transaction is one Yahoo transaction. At is zero when Yahoo supplied no
// timestamp; those rows cannot be assigned a historical date.
type Transaction struct {
	Key       string
	Type      string
	At        time.Time
	CreatedAt time.Time
}

// Game is one scheduled NHL game in the league's NHL season.
type Game struct {
	ID        int64
	Date      time.Time
	Start     time.Time
	Final     bool
	HomeScore int32
	AwayScore int32
	CreatedAt time.Time
	UpdatedAt time.Time
}

// Input is the exact evidence available for one league.
type Input struct {
	League       League
	Standings    []Capture
	Rosters      []Capture
	Transactions []Transaction
	Games        []Game
}

// SourceRef identifies the database source row or row set behind an event.
type SourceRef struct {
	Kind string `json:"kind"`
	Key  string `json:"key"`
}

// Event is one dated piece of evidence, or an explicit missing capture.
// Date is empty only for a transaction whose source timestamp is absent.
type Event struct {
	Date              string    `json:"date"`
	Time              string    `json:"time,omitempty"`
	Source            SourceRef `json:"source"`
	State             string    `json:"state"`
	Revised           bool      `json:"revised,omitempty"`
	IntradayAmbiguous bool      `json:"intraday_ambiguous,omitempty"`
	Rows              int       `json:"rows,omitempty"`
	Teams             int       `json:"teams,omitempty"`
	TransactionType   string    `json:"transaction_type,omitempty"`
	HomeScore         *int32    `json:"home_score,omitempty"`
	AwayScore         *int32    `json:"away_score,omitempty"`
}

// Coverage summarizes the audit without hiding the per-date events.
type Coverage struct {
	ExpectedDates          int `json:"expected_dates"`
	StandingsCapturedDates int `json:"standings_captured_dates"`
	StandingsPartialDates  int `json:"standings_partial_dates"`
	StandingsMissingDates  int `json:"standings_missing_dates"`
	RosterCapturedDates    int `json:"roster_captured_dates"`
	RosterPartialDates     int `json:"roster_partial_dates"`
	RosterMissingDates     int `json:"roster_missing_dates"`
	NHLFinalGames          int `json:"nhl_final_games"`
	NHLUnfinishedGames     int `json:"nhl_unfinished_games"`
	UndatedTransactions    int `json:"undated_transactions"`
	AmbiguousTransactions  int `json:"ambiguous_transactions"`
}

// Timeline is a stable, source-linked reconstruction of one league season.
type Timeline struct {
	LeagueID int32    `json:"league_id"`
	Season   int32    `json:"season"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Coverage Coverage `json:"coverage"`
	Events   []Event  `json:"events"`
}

// Build constructs the timeline. A missing league date range is an error:
// without it, absent capture dates cannot be distinguished from off-season.
func Build(in Input) (Timeline, error) {
	start, end := day(in.League.Start), day(in.League.End)
	if start.IsZero() || end.IsZero() || end.Before(start) {
		return Timeline{}, fmt.Errorf("league %d has no valid season date range", in.League.ID)
	}
	t := Timeline{LeagueID: in.League.ID, Season: in.League.Season,
		From: dateText(start), To: dateText(end)}
	rosterDates := captureDates(in.Rosters)
	standingsDates := captureDates(in.Standings)
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		t.Coverage.ExpectedDates++
		t.Events = append(t.Events,
			captureEvent(in.League, SourceStandings, d, standingsDates[dateText(d)], &t.Coverage),
			captureEvent(in.League, SourceRoster, d, rosterDates[dateText(d)], &t.Coverage))
	}
	t.addTransactions(in.Transactions, rosterDates, start, end)
	t.addGames(in.Games, start, end)
	sort.SliceStable(t.Events, func(i, j int) bool { return eventLess(t.Events[i], t.Events[j]) })
	return t, nil
}

func captureDates(rows []Capture) map[string][]Capture {
	byDate := make(map[string][]Capture)
	for _, row := range rows {
		if !row.Date.IsZero() {
			key := dateText(day(row.Date))
			byDate[key] = append(byDate[key], row)
		}
	}
	return byDate
}

func captureEvent(league League, kind string, d time.Time, rows []Capture, c *Coverage) Event {
	teams := make(map[int32]struct{}, len(rows))
	revised := false
	for _, row := range rows {
		teams[row.TeamID] = struct{}{}
		revised = revised || later(row.UpdatedAt, row.CreatedAt)
	}
	state := captureState(len(teams), league.NumTeams)
	countCapture(kind, state, c)
	return Event{Date: dateText(d), Source: SourceRef{Kind: kind,
		Key: fmt.Sprintf("league:%d/date:%s", league.ID, dateText(d))}, State: state,
		Revised: revised, Rows: len(rows), Teams: len(teams)}
}

func captureState(teams int, expected int32) string {
	if teams == 0 {
		return StateMissing
	}
	if expected > 0 && teams < int(expected) {
		return StatePartial
	}
	return StateCaptured
}

func countCapture(kind, state string, c *Coverage) {
	standings := kind == SourceStandings
	switch {
	case standings && state == StateCaptured:
		c.StandingsCapturedDates++
	case standings && state == StatePartial:
		c.StandingsPartialDates++
	case standings:
		c.StandingsMissingDates++
	case state == StateCaptured:
		c.RosterCapturedDates++
	case state == StatePartial:
		c.RosterPartialDates++
	default:
		c.RosterMissingDates++
	}
}

func (t *Timeline) addTransactions(rows []Transaction, rosters map[string][]Capture, start, end time.Time) {
	seenTimes := make(map[int64]int)
	for _, row := range rows {
		if !row.At.IsZero() {
			seenTimes[row.At.Unix()]++
		}
	}
	for _, row := range rows {
		transactionDate := resource.StandingsCaptureDate(row.At)
		if !row.At.IsZero() && (transactionDate.Before(start) || transactionDate.After(end)) {
			continue
		}
		e := Event{Source: SourceRef{Kind: SourceTransaction, Key: row.Key},
			State: StateCaptured, TransactionType: row.Type}
		if row.At.IsZero() {
			e.State = StateUndated
			e.IntradayAmbiguous = true
			t.Coverage.UndatedTransactions++
		} else {
			e.Date = dateText(transactionDate)
			e.Time = row.At.UTC().Format(time.RFC3339)
			e.IntradayAmbiguous = len(rosters[e.Date]) > 0 || seenTimes[row.At.Unix()] > 1
		}
		if e.IntradayAmbiguous {
			t.Coverage.AmbiguousTransactions++
		}
		t.Events = append(t.Events, e)
	}
}

func (t *Timeline) addGames(rows []Game, start, end time.Time) {
	for _, row := range rows {
		d := day(row.Date)
		if d.Before(start) || d.After(end) {
			continue
		}
		e := Event{Date: dateText(d), Source: SourceRef{Kind: SourceNHLGame,
			Key: fmt.Sprintf("game:%d", row.ID)}, State: StateUnfinished}
		if !row.Start.IsZero() {
			e.Time = row.Start.UTC().Format(time.RFC3339)
		}
		if row.Final {
			e.State = StateFinal
			e.HomeScore, e.AwayScore = &row.HomeScore, &row.AwayScore
			t.Coverage.NHLFinalGames++
		} else {
			t.Coverage.NHLUnfinishedGames++
		}
		t.Events = append(t.Events, e)
	}
}

func eventLess(a, b Event) bool {
	if a.Date != b.Date {
		if a.Date == "" {
			return false
		}
		if b.Date == "" {
			return true
		}
		return a.Date < b.Date
	}
	if a.Time != b.Time {
		return a.Time < b.Time
	}
	if a.Source.Kind != b.Source.Kind {
		return a.Source.Kind < b.Source.Kind
	}
	return a.Source.Key < b.Source.Key
}

func day(t time.Time) time.Time {
	if t.IsZero() {
		return time.Time{}
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func dateText(t time.Time) string { return t.Format(time.DateOnly) }

func later(updated, created time.Time) bool {
	return !updated.IsZero() && !created.IsZero() && updated.After(created)
}
