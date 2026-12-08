package tradecompare

// A small category league (goals, assists, saves, save percentage; one C,
// LW, D and G seat, two bench seats, one IR seat) of season 2026, whose
// trades process at once, two full rosters over four NHL clubs that play
// every day, and a fake Source serving them. Yahoo player Y is NHL player
// Y + fxNHLOffset; club k's players are named in fxRoster*.

import (
	"context"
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
	fxLeagueID  = 1001
	fxSeason    = 2026
	fxNHLSeason = 20262027
	fxNHLOffset = 8000

	statGoals   = 1
	statAssists = 2
	statSaves   = 25
	statSavePct = 26

	fxScheduleDays   = 28
	fxPlayedGames    = 20
	fxEveningUTCHour = 25 // 17:00 PT, the next UTC day
	fxDraws          = 200
	fxToi            = 1100
)

// fxNow is 08:00 PT on Dec 7, before any game: the current fantasy day.
var fxNow = time.Date(2026, time.December, 7, 16, 0, 0, 0, time.UTC)

var fxToday = time.Date(2026, time.December, 7, 0, 0, 0, 0, time.UTC)

func fxSnapshot(categories []draft.StatCategory) draft.RulesSnapshot {
	if categories == nil {
		categories = []draft.StatCategory{
			{StatID: statGoals, Abbr: "G", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
			{StatID: statAssists, Abbr: "A", PositionTypes: []string{"P"}, Direction: draft.HigherIsBetter, Enabled: true},
			{StatID: statSaves, Abbr: "SV", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
			{StatID: statSavePct, Abbr: "SV%", PositionTypes: []string{"G"}, Direction: draft.HigherIsBetter, Enabled: true},
		}
	}
	return draft.RulesSnapshot{
		Source: draft.SourceYahooAPI, Hash: "rules-hash",
		Rules: draft.Rules{
			LeagueKey: "465.l.1001", LeagueID: fxLeagueID, Season: fxSeason, ScoringType: "roto",
			Categories: categories,
			RosterSlots: []draft.RosterSlot{
				{Position: "C", Count: 1, Starting: true}, {Position: "LW", Count: 1, Starting: true},
				{Position: "D", Count: 1, Starting: true}, {Position: "G", Count: 1, Starting: true},
				{Position: "BN", Count: 2}, {Position: "IR", Count: 1},
			},
			Settings: map[string]string{
				"waiver_time": "0", "waiver_type": "R", "waiver_rule": "continuous", "uses_faab": "0",
				"max_adds": "50", "max_weekly_adds": "4", "min_games_played": "3",
				trade.RuleTradeEndDate: "2027-03-03", trade.RuleTradeRatifyType: "none", trade.RuleCantCutList: "none",
			},
		},
	}
}

// fxSpec is one player: his slot (empty for an unrostered one), positions
// and club; noNHL players have no NHL match.
type fxSpec struct {
	id        int
	slot      string
	positions []string
	club      int64
	noNHL     bool
}

var fxRosterA = []fxSpec{
	{101, "C", []string{"C"}, 1, false}, {102, "LW", []string{"LW"}, 1, false}, {103, "D", []string{"D"}, 2, false},
	{104, "G", []string{"G"}, 1, false}, {105, "BN", []string{"C"}, 3, false}, {106, "BN", []string{"D"}, 4, false},
}

var fxRosterB = []fxSpec{
	{201, "C", []string{"C"}, 2, false}, {202, "LW", []string{"LW"}, 3, false}, {203, "D", []string{"D"}, 3, false},
	{204, "G", []string{"G"}, 2, false}, {205, "BN", []string{"C"}, 4, false}, {206, "BN", []string{"D"}, 4, false},
}

var fxFreeAgents = []fxSpec{
	{301, "", []string{"C"}, 3, false}, {302, "", []string{"LW"}, 4, false}, {303, "", []string{"D"}, 2, false},
}

func (s fxSpec) player() planner.RosterPlayer {
	return planner.RosterPlayer{YahooPlayerID: s.id, Name: name(s.id), EligiblePositions: s.positions, Slot: s.slot,
		Availability: planner.AvailableHealthy, NHLTeamID: s.club}
}

func (s fxSpec) goalie() bool { return s.positions[0] == "G" }

func name(id int) string { return "Player " + string(rune('A'+id%26)) }

// fxGames are the clubs' games of the 28 days from today: on even days 1
// hosts 2 and 3 hosts 4, on odd days 1 hosts 3 and 2 hosts 4.
func fxGames() []planner.Game {
	var games []planner.Game
	for d := range fxScheduleDays {
		day := fxToday.AddDate(0, 0, d)
		pairs := [2][2]int64{{1, 2}, {3, 4}}
		if d%2 == 1 {
			pairs = [2][2]int64{{1, 3}, {2, 4}}
		}
		for k, pair := range pairs {
			games = append(games, planner.Game{ID: int64(1000 + d*10 + k), HomeTeamID: pair[0], AwayTeamID: pair[1],
				Day: day, Start: day.Add(fxEveningUTCHour * time.Hour), Playable: true})
		}
	}
	return games
}

// fxSource serves the fixture; each field changes one answer.
type fxSource struct {
	snapshot     draft.RulesSnapshot
	rosterA      []fxSpec
	rosterDates  [2]time.Time
	poolDate     time.Time
	schedule     planner.ScheduleCoverage
	prior        projection.Snapshot
	priorErr     error
	season       forecast.SeasonData
	loadedTrades int
	priorCalls   int
}

func newSource(t *testing.T) *fxSource {
	t.Helper()
	return &fxSource{
		snapshot: fxSnapshot(nil), rosterA: fxRosterA, rosterDates: [2]time.Time{fxToday, fxToday}, poolDate: fxToday,
		prior: fxPrior(), season: fxSeasonData(),
	}
}

func (f *fxSource) Constraints(context.Context, int, int) (planner.Constraints, error) {
	return planner.ConstraintsFor(f.snapshot), nil
}

func (f *fxSource) LoadTrade(_ context.Context, req trade.Request) (trade.Loaded, error) {
	f.loadedTrades++
	c := planner.ConstraintsFor(f.snapshot)
	loaded := trade.Loaded{Constraints: c, Rules: trade.RulesFor(f.snapshot), RosterDates: f.rosterDates,
		ReplacementRosterDate: f.poolDate, Schedule: f.schedule}
	in := trade.Input{Now: req.Now, From: req.From, To: req.To, ScheduledThrough: fxToday.AddDate(0, 0, fxScheduleDays-1)}
	for i, roster := range [2][]fxSpec{f.rosterA, fxRosterB} {
		side := trade.Side{TeamID: req.Teams[i].TeamID, Sends: req.Teams[i].Sends, Drops: req.Teams[i].Drops,
			Budget: c.RemainingAdds(0, 0)}
		for _, s := range roster {
			side.Roster = append(side.Roster, s.player())
		}
		in.Sides[i] = side
	}
	for _, g := range fxGames() {
		if !g.Day.After(req.To) {
			in.Games = append(in.Games, g)
		}
	}
	available, err := c.ClaimProcessDate(req.Now)
	if err != nil {
		return trade.Loaded{}, err
	}
	if !f.poolDate.IsZero() {
		for _, s := range fxFreeAgents {
			in.Replacements = append(in.Replacements, planner.Candidate{Player: s.player(), AvailableFrom: available})
		}
	}
	loaded.Input = in
	return loaded, nil
}

func (f *fxSource) Pool(context.Context, string) ([]PoolPlayer, error) {
	var out []PoolPlayer
	for _, roster := range [][]fxSpec{f.rosterA, fxRosterB, fxFreeAgents} {
		for _, s := range roster {
			p := PoolPlayer{YahooPlayerID: s.id, Name: name(s.id), Team: "T", Positions: s.positions}
			if !s.noNHL {
				p.NHLPlayerID = int64(s.id + fxNHLOffset)
			}
			out = append(out, p)
		}
	}
	return out, nil
}

func (f *fxSource) Prior(context.Context, int) (projection.Snapshot, error) {
	f.priorCalls++
	return f.prior, f.priorErr
}

func (f *fxSource) Season(context.Context, int) (forecast.SeasonData, error) {
	return f.season, nil
}

func allSpecs() []fxSpec {
	return append(append(append([]fxSpec{}, fxRosterA...), fxRosterB...), fxFreeAgents...)
}

// fxPrior projects every fixture player as of the season's first day.
func fxPrior() projection.Snapshot {
	snapshot := projection.Snapshot{TargetSeason: fxNHLSeason, AsOf: time.Date(2026, time.October, 7, 0, 0, 0, 0, time.UTC),
		Config: projection.DefaultConfig()}
	for _, s := range allSpecs() {
		id, club := int64(s.id+fxNHLOffset), s.club
		p := projection.PlayerProjection{PlayerKey: "p", PlayerID: &id, TeamID: &club, Position: s.positions[0]}
		if s.goalie() {
			p.Kind, p.Position = projection.PlayerKindGoalie, "G"
			p.Values = estimates(map[projection.Stat]float64{
				projection.StatGamesPlayed: 60, projection.StatGamesStarted: 60, projection.StatTOISeconds: 60 * forecast.RegulationSeconds,
				projection.StatShotsAgainst: 60 * 28, projection.StatSaves: 60 * 28 * (0.90 + float64(s.id%3)/100),
				projection.StatWins: 30, projection.StatShutouts: 3,
			})
		} else {
			p.Kind = projection.PlayerKindSkater
			scale := 1 + float64(s.id%7)/10
			p.Values = estimates(map[projection.Stat]float64{
				projection.StatGamesPlayed: 80, projection.StatTOISeconds: 80 * fxToi,
				projection.StatGoals: 15 * scale, projection.StatAssists: 25 * scale, projection.StatShotsOnGoal: 180,
				projection.StatPenaltyMinutes: 20, projection.StatHits: 60, projection.StatBlockedShots: 40,
				projection.StatPowerPlayPoints: 10, projection.StatPlusMinus: 0,
			})
		}
		snapshot.Players = append(snapshot.Players, p)
	}
	return snapshot
}

func estimates(values map[projection.Stat]float64) map[projection.Stat]projection.Estimate {
	out := make(map[projection.Stat]projection.Estimate, len(values))
	for stat, mean := range values {
		out[stat] = projection.Estimate{Mean: mean, Low: mean * 0.8, High: mean * 1.2}
	}
	return out
}

// fxSeasonData is twenty games before today, every second day back from
// Dec 6, with every fixture player's line.
func fxSeasonData() forecast.SeasonData {
	data := forecast.SeasonData{Season: fxNHLSeason}
	for g := range fxPlayedGames {
		date := fxToday.AddDate(0, 0, -1-2*g)
		pairs := [2][2]int64{{1, 2}, {3, 4}}
		if g%2 == 1 {
			pairs = [2][2]int64{{1, 3}, {2, 4}}
		}
		for k, pair := range pairs {
			game := forecast.Game{ID: int64(100 + g*10 + k), Date: date, HomeTeamID: pair[0], AwayTeamID: pair[1]}
			data.Games = append(data.Games, game)
			for _, s := range allSpecs() {
				if s.club != pair[0] && s.club != pair[1] {
					continue
				}
				id := int64(s.id + fxNHLOffset)
				if s.goalie() {
					data.Goalies = append(data.Goalies, forecast.GoalieGame{PlayerID: id, GameID: game.ID, TeamID: s.club, Date: date,
						Started: true, Won: g%2 == 0, TOISeconds: forecast.RegulationSeconds, ShotsAgainst: 28, Saves: 25 + s.id%3, GoalsAgainst: 3 - s.id%3})
					continue
				}
				k := s.id + g
				data.Skaters = append(data.Skaters, forecast.SkaterGame{PlayerID: id, GameID: game.ID, TeamID: s.club, Date: date,
					Position: s.positions[0], TOISeconds: fxToi, Goals: boolInt(k%4 == 0), Assists: boolInt(k%3 == 0), ShotsOnGoal: 2 + k%3})
			}
		}
	}
	return data
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func compare(t *testing.T, source *fxSource, req Request) Report {
	t.Helper()
	report, err := Service{Source: source, Draws: fxDraws}.Compare(context.Background(), req)
	require.NoError(t, err)
	return report
}

// twoForOne: A sends its C and bench C for B's C; B drops its bench D.
func twoForOne() Request {
	return Request{Season: fxSeason, LeagueID: fxLeagueID, HorizonDays: DefaultHorizonDays, Now: fxNow,
		Teams: [2]TeamRequest{{TeamID: fxTeamA, Sends: []int{101, 105}}, {TeamID: fxTeamB, Sends: []int{201}, Drops: []int{206}}}}
}
