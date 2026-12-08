package tradeeval

// A small category league (goals, assists, goals-against average, saves,
// save percentage; one C, LW, D and G seat, two bench seats, one IR seat) whose
// trades process at once, two full rosters, and a hand-built forecast: each
// player's line in each of his club's games, per draw. Every player plays
// for his own club (his Yahoo ID) and has NHL ID Yahoo ID + fxNHLOffset.

import (
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
)

const (
	fxTeamA     = 10
	fxTeamB     = 20
	fxNHLOffset = 1000

	statGoals   = 1
	statAssists = 2
	statGAA     = 23
	statSaves   = 25
	statSavePct = 26

	fxEveningUTCHour = 25 // 17:00 PT, the next UTC day
	fxEpsilon        = 1e-9
)

func fxDay(d int) time.Time { return time.Date(2026, time.December, d, 0, 0, 0, 0, time.UTC) }

// fxNow is 08:00 PT on Dec 7, before any game.
var fxNow = time.Date(2026, time.December, 7, 16, 0, 0, 0, time.UTC)

// fxDays are the horizon's two fantasy days.
var fxDays = []time.Time{fxDay(7), fxDay(8)}

func fxSnapshot(settings map[string]string) draft.RulesSnapshot {
	base := map[string]string{
		"waiver_time": "0", "waiver_type": "R", "waiver_rule": "continuous", "uses_faab": "0",
		"max_adds": "50", "max_weekly_adds": "4", "min_games_played": "3",
		trade.RuleTradeEndDate: "2027-03-03", trade.RuleTradeRatifyType: "none", trade.RuleCantCutList: "none",
	}
	for k, v := range settings {
		base[k] = v
	}
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: "465.l.1001", LeagueID: 1001, Season: 2026, ScoringType: "roto",
			Categories: []draft.StatCategory{
				{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statAssists, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statGAA, Abbr: "GAA", PositionTypes: []string{"G"}, Direction: draft.LowerIsBetter, Enabled: true},
				{StatID: statSaves, Abbr: "SV", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
				{StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
			},
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 1, Starting: true}, {Position: "LW", Count: 1, Starting: true},
				{Position: "D", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true},
				{Position: "BN", Count: 2}, {Position: "IR", Count: 1},
			},
			Settings: base,
		},
	}
}

func fxConstraints(t *testing.T, settings map[string]string) (planner.Constraints, trade.Rules) {
	t.Helper()
	snapshot := fxSnapshot(settings)
	c := planner.ConstraintsFor(snapshot)
	require.NoError(t, c.Err())
	return c, trade.RulesFor(snapshot)
}

var fxWeights = map[int]float64{statGoals: 1, statAssists: 1, statGAA: 1, statSaves: 1, statSavePct: 1}

func fxPlayer(id int, slot string, positions ...string) planner.RosterPlayer {
	return planner.RosterPlayer{YahooPlayerID: id, EligiblePositions: positions, Slot: slot,
		Availability: planner.AvailableHealthy, NHLTeamID: int64(id)}
}

// fxRosterA and fxRosterB fill all six active seats.
func fxRosterA() []planner.RosterPlayer {
	return []planner.RosterPlayer{
		fxPlayer(1, "C", "C"), fxPlayer(2, "LW", "LW"), fxPlayer(3, "D", "D"), fxPlayer(4, "G", "G"),
		fxPlayer(5, "BN", "C"), fxPlayer(6, "BN", "D"),
	}
}

func fxRosterB() []planner.RosterPlayer {
	return []planner.RosterPlayer{
		fxPlayer(21, "C", "C"), fxPlayer(22, "LW", "LW"), fxPlayer(23, "D", "D"), fxPlayer(24, "G", "G"),
		fxPlayer(25, "BN", "C"), fxPlayer(26, "BN", "D"),
	}
}

func fxGameID(club int64, day time.Time) int64 { return club*100 + int64(day.Day()) }

// fxGames gives every listed club a game on each horizon day.
func fxGames(clubs ...int64) []planner.Game {
	var games []planner.Game
	for _, club := range clubs {
		for _, day := range fxDays {
			games = append(games, planner.Game{
				ID: fxGameID(club, day), HomeTeamID: club, AwayTeamID: club + 500, Day: day,
				Start: day.Add(fxEveningUTCHour * time.Hour), Playable: true,
			})
		}
	}
	return games
}

// fxSkater is a skater's line in one game.
func fxSkater(goals, assists int32) forecast.Line {
	var l forecast.Line
	l.Set(projection.StatGamesPlayed, 1)
	l.Set(projection.StatGoals, goals)
	l.Set(projection.StatAssists, assists)
	return l
}

// fxStart is a goalie's start.
func fxStart(shots, saves int32) forecast.Line {
	var l forecast.Line
	l.Set(projection.StatGamesPlayed, 1)
	l.Set(projection.StatGamesStarted, 1)
	l.Set(projection.StatTOISeconds, forecast.RegulationSeconds)
	l.Set(projection.StatShotsAgainst, shots)
	l.Set(projection.StatSaves, saves)
	l.Set(projection.StatGoalsAgainst, shots-saves)
	return l
}

// fxForecast is a hand-built forecast: per Yahoo player, his lines per
// horizon day (index into fxDays), per draw.
type fxForecast struct {
	draws   int
	kinds   map[int]projection.PlayerKind
	lines   map[int][][]forecast.Line // yahoo -> [day][draw]
	refused error
	kept    []int64
}

func newFxForecast(draws int) *fxForecast {
	return &fxForecast{draws: draws, kinds: map[int]projection.PlayerKind{}, lines: map[int][][]forecast.Line{}}
}

// set gives a player the same line on every day and in every draw.
func (f *fxForecast) set(id int, kind projection.PlayerKind, line forecast.Line) *fxForecast {
	perDraw := make([]forecast.Line, f.draws)
	for d := range perDraw {
		perDraw[d] = line
	}
	return f.setDays(id, kind, perDraw, perDraw)
}

// setDays gives a player his lines per draw on each horizon day.
func (f *fxForecast) setDays(id int, kind projection.PlayerKind, days ...[]forecast.Line) *fxForecast {
	f.kinds[id] = kind
	f.lines[id] = days
	return f
}

func (f *fxForecast) nhlIDs() map[int]int64 {
	ids := map[int]int64{}
	for id := range f.lines {
		ids[id] = int64(id + fxNHLOffset)
	}
	return ids
}

// result summarizes the draws as forecast.Simulate would: per game the
// share of draws played and the mean line, per player the mean totals.
func (f *fxForecast) result() forecast.Result {
	var r forecast.Result
	for _, id := range slices.Sorted(maps.Keys(f.lines)) {
		days := f.lines[id]
		p := forecast.PlayerForecast{PlayerID: int64(id + fxNHLOffset), Kind: f.kinds[id], TeamID: int64(id),
			Stats: map[projection.Stat]forecast.Distribution{}}
		totals := map[projection.Stat]float64{}
		for k, perDraw := range days {
			date := forecast.DateForecast{Date: fxDays[k], GameID: fxGameID(int64(id), fxDays[k]), Means: map[projection.Stat]float64{}}
			for _, line := range perDraw {
				if v, _ := line.Value(projection.StatGamesPlayed); v > 0 {
					date.PlayProb += 1 / float64(f.draws)
				}
				for _, stat := range fxStats {
					v, _ := line.Value(stat)
					date.Means[stat] += float64(v) / float64(f.draws)
					totals[stat] += float64(v) / float64(f.draws)
				}
			}
			p.Dates = append(p.Dates, date)
		}
		for stat, mean := range totals {
			p.Stats[stat] = forecast.Distribution{Mean: mean}
		}
		r.Players = append(r.Players, p)
	}
	return r
}

var fxStats = []projection.Stat{
	projection.StatGamesPlayed, projection.StatGoals, projection.StatAssists, projection.StatTOISeconds,
	projection.StatShotsAgainst, projection.StatSaves, projection.StatGoalsAgainst,
}

// source is the draw source: it records what it was asked for.
func (f *fxForecast) source(keep []int64) (forecast.GameDraws, error) {
	f.kept = keep
	if f.refused != nil {
		return forecast.GameDraws{}, f.refused
	}
	draws := forecast.GameDraws{Draws: f.draws, Players: map[int64]forecast.PlayerGameDraws{}}
	for _, nhl := range keep {
		id := int(nhl - fxNHLOffset)
		days, ok := f.lines[id]
		if !ok {
			continue
		}
		p := forecast.PlayerGameDraws{}
		for k, perDraw := range days {
			p.GameIDs = append(p.GameIDs, fxGameID(int64(id), fxDays[k]))
			p.Lines = append(p.Lines, perDraw)
		}
		draws.Players[nhl] = p
	}
	return draws, nil
}

// fxScenario builds the trade of the two rosters.
func fxScenario(t *testing.T, c planner.Constraints, rules trade.Rules, in trade.Input) trade.Scenario {
	t.Helper()
	s, err := trade.Build(c, rules, in)
	require.NoError(t, err)
	return s
}

// fxTradeInput is A sending sendsA for B's sendsB over the two days.
func fxTradeInput(sendsA, sendsB []int) trade.Input {
	var clubs []int64
	for _, p := range append(fxRosterA(), fxRosterB()...) {
		clubs = append(clubs, p.NHLTeamID)
	}
	return trade.Input{
		Now: fxNow, From: fxDay(7), To: fxDay(8), ScheduledThrough: fxDay(8),
		Sides: [2]trade.Side{
			{TeamID: fxTeamA, Roster: fxRosterA(), Sends: sendsA, Budget: planner.AddBudget{Remaining: 3, Limited: true}},
			{TeamID: fxTeamB, Roster: fxRosterB(), Sends: sendsB, Budget: planner.AddBudget{Remaining: 3, Limited: true}},
		},
		Games: fxGames(clubs...),
	}
}

func fxEvaluate(t *testing.T, c planner.Constraints, s trade.Scenario, games []planner.Game, f *fxForecast) Evaluation {
	t.Helper()
	ev, err := Evaluate(c, s, Input{
		Now: fxNow, Games: games, NHLPlayerIDs: f.nhlIDs(), Forecast: f.result(), Weights: fxWeights, Draws: f.source,
	})
	require.NoError(t, err)
	return ev
}

func fxCategory(t *testing.T, team TeamEvaluation, statID int) CategoryOutcome {
	t.Helper()
	for _, c := range team.Categories {
		if c.StatID == statID {
			return c
		}
	}
	require.Failf(t, "no category", "stat %d", statID)
	return CategoryOutcome{}
}

func fxUsage(t *testing.T, team TeamEvaluation, id int) PlayerUsage {
	t.Helper()
	for _, p := range team.Players {
		if p.YahooPlayerID == id {
			return p
		}
	}
	require.Failf(t, "no player", "Yahoo player %d", id)
	return PlayerUsage{}
}
