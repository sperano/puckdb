package tradeeval

import (
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/draft"
	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
)

// clubDay is one club's fantasy day.
type clubDay struct {
	club int64
	day  time.Time
}

// gameForecast is a player's forecast in one game.
type gameForecast struct {
	gameID   int64
	value    float64
	playProb float64
}

// team is one side's evaluation state.
type team struct {
	scenario   trade.TeamScenario
	added      []ChosenReplacement
	considered int
}

type evaluator struct {
	c          planner.Constraints
	s          trade.Scenario
	in         Input
	categories []scoring
	refs       references
	forecasts  map[int64]forecast.PlayerForecast
	gameOf     map[clubDay]int64
	days       []time.Time
	cache      map[playerDay]gameForecast
	teams      [2]team
}

type playerDay struct {
	yahooID int
	day     time.Time
}

func newEvaluator(c planner.Constraints, s trade.Scenario, in Input, categories []scoring) *evaluator {
	e := &evaluator{
		c: c, s: s, in: in, categories: categories, refs: referencesOf(in.Forecast),
		forecasts: make(map[int64]forecast.PlayerForecast, len(in.Forecast.Players)),
		gameOf:    map[clubDay]int64{}, cache: map[playerDay]gameForecast{},
	}
	for _, p := range in.Forecast.Players {
		e.forecasts[p.PlayerID] = p
	}
	for _, g := range in.Games {
		if g.Playable {
			day := truncateDay(g.Day)
			e.gameOf[clubDay{g.HomeTeamID, day}] = g.ID
			e.gameOf[clubDay{g.AwayTeamID, day}] = g.ID
		}
	}
	for day := truncateDay(s.Horizon.From); !day.After(truncateDay(s.Horizon.To)); day = day.AddDate(0, 0, 1) {
		e.days = append(e.days, day)
	}
	return e
}

// forecastOf returns the forecast of a Yahoo player, and false without an
// NHL ID or a forecast.
func (e *evaluator) forecastOf(yahooID int) (forecast.PlayerForecast, bool) {
	nhl, ok := e.in.NHLPlayerIDs[yahooID]
	if !ok {
		return forecast.PlayerForecast{}, false
	}
	f, ok := e.forecasts[nhl]
	return f, ok
}

// game returns a player's forecast in his club's game of day; zero when he
// has no game that day or no forecast of it.
func (e *evaluator) game(player planner.RosterPlayer, day time.Time) gameForecast {
	key := playerDay{player.YahooPlayerID, day}
	if g, ok := e.cache[key]; ok {
		return g
	}
	var g gameForecast
	gameID, hasGame := e.gameOf[clubDay{player.NHLTeamID, day}]
	f, known := e.forecastOf(player.YahooPlayerID)
	if hasGame && known && player.NHLTeamID != 0 {
		g.gameID = gameID
		for _, date := range f.Dates {
			if date.GameID == gameID {
				g.playProb = date.PlayProb
				g.value = lineValue(e.categories, e.refs, f.Kind, func(stat projection.Stat) float64 { return date.Means[stat] })
			}
		}
	}
	e.cache[key] = g
	return g
}

// rosterOn is the team's roster on day: the current one without the trade,
// and with it the current one until the processing day, then the after
// roster plus the replacements that joined by day.
func (e *evaluator) rosterOn(t *team, withTrade bool, day time.Time, added []ChosenReplacement) []planner.RosterPlayer {
	if !withTrade || day.Before(e.s.ProcessDay) {
		return t.scenario.Before
	}
	roster := slices.Clone(t.scenario.After)
	for _, r := range added {
		if !r.JoinDay.After(day) {
			player := r.Player
			player.Slot = draft.SlotBench
			roster = append(roster, player)
		}
	}
	return roster
}

// lineup returns the players a roster's lineup starts on day and its
// expected value.
func (e *evaluator) lineup(day time.Time, roster []planner.RosterPlayer) ([]planner.RosterPlayer, float64) {
	byID := make(map[int]planner.RosterPlayer, len(roster))
	for _, p := range roster {
		byID[p.YahooPlayerID] = p
	}
	value := func(id int) float64 { return e.game(byID[id], day).value }
	started := e.c.DayLineup(day, e.in.Now, roster, e.in.Games, value)
	players := make([]planner.RosterPlayer, 0, len(started))
	total := 0.0
	for _, id := range started {
		players = append(players, byID[id])
		total += value(id)
	}
	return players, total
}

// afterValue is the expected lineup value of the team's after rosters from
// the processing day on, with the replacements added.
func (e *evaluator) afterValue(t *team, added []ChosenReplacement) float64 {
	total := 0.0
	for _, day := range e.days {
		if day.Before(e.s.ProcessDay) {
			continue
		}
		_, v := e.lineup(day, e.rosterOn(t, true, day, added))
		total += v
	}
	return total
}

// keep lists the NHL IDs of every player either team may start.
func (e *evaluator) keep() []int64 {
	var ids []int64
	add := func(player planner.RosterPlayer) {
		if nhl, ok := e.in.NHLPlayerIDs[player.YahooPlayerID]; ok && !slices.Contains(ids, nhl) {
			ids = append(ids, nhl)
		}
	}
	for i := range e.teams {
		for _, p := range e.teams[i].scenario.Before {
			add(p)
		}
		for _, p := range e.teams[i].scenario.After {
			add(p)
		}
		for _, r := range e.teams[i].added {
			add(r.Player)
		}
	}
	slices.Sort(ids)
	return ids
}

func (e *evaluator) newTeam(s trade.TeamScenario) team {
	return team{scenario: s}
}

// truncateDay drops the time of a date held at midnight UTC.
func truncateDay(t time.Time) time.Time {
	year, month, day := t.UTC().Date()
	return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
}
