package rotoodds

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/projection"
)

// ErrInvalidInput means the simulation input is unusable.
var ErrInvalidInput = errors.New("invalid roto input")

// Start is one lineup start of the rest of the season: a player in a
// starting slot on a day his club plays GameID.
type Start struct {
	Date          time.Time
	YahooPlayerID int
	NHLPlayerID   int64
	Kind          projection.PlayerKind
	Slot          string
	GameID        int64
}

// Team is one team of the league: its season-to-date totals and games
// counted per starting position (under the limits), and its starts from
// the cutoff to the season's end, in date order.
type Team struct {
	TeamID  int
	Current matchupodds.Totals
	Used    map[string]int64
	Starts  []Start
}

// Input is everything Simulate reads: the rules, every team of the league
// and the number of joint forecast draws the starts are played in.
type Input struct {
	Rules Rules
	Teams []Team
	Draws int
}

// remaining reports whether any team has a start left.
func (in Input) remaining() bool {
	return slices.ContainsFunc(in.Teams, func(t Team) bool { return len(t.Starts) > 0 })
}

// Simulate plays the rest of the season in every draw of the given games
// (in.Draws draws of the starters' games; the service builds them with
// forecast.SimulateGamesInChunks) and ranks the teams. The same input
// always gives the same odds.
func Simulate(in Input, games forecast.GameDraws) (Odds, error) {
	sim, err := newSimulation(in)
	if err != nil {
		return Odds{}, err
	}
	if err := sim.addChunk(games); err != nil {
		return Odds{}, err
	}
	return sim.finish()
}

func validate(in Input) error {
	switch {
	case in.Draws <= 0:
		return fmt.Errorf("%w: %d draws", ErrInvalidInput, in.Draws)
	case len(in.Rules.Categories) == 0:
		return fmt.Errorf("%w: no scoring category", ErrInvalidInput)
	case len(in.Teams) < 2:
		return fmt.Errorf("%w: %d teams", ErrInvalidInput, len(in.Teams))
	}
	seen := make(map[int]bool, len(in.Teams))
	for _, team := range in.Teams {
		if seen[team.TeamID] {
			return fmt.Errorf("%w: team %d listed twice", ErrInvalidInput, team.TeamID)
		}
		seen[team.TeamID] = true
		for _, s := range team.Starts {
			if _, ok := in.Rules.position(s.Slot); !ok {
				return fmt.Errorf("%w: team %d starts player %d in %q, not a starting position", ErrInvalidInput, team.TeamID, s.YahooPlayerID, s.Slot)
			}
		}
	}
	return nil
}

// planStart is a start the forecast can play: the player's kind and his
// lines of the started game in the forecast's draws.
type planStart struct {
	nhlID int64
	game  int
	kind  projection.PlayerKind
}

// planDay is one fantasy day of a team: its playable starts and the
// position each fills.
type planDay struct {
	starts    []planStart
	positions []int
}

// simulation plays the draws chunk by chunk (forecast.SimulateGamesInChunks)
// and accumulates the results.
type simulation struct {
	in       Input
	limits   []int64
	used     [][]int64 // per team, per position: games counted so far
	plans    [][]planDay
	coverage []TeamCoverage
	resolved bool
	acc      *accumulator
	draws    int
}

func newSimulation(in Input) (*simulation, error) {
	if err := validate(in); err != nil {
		return nil, err
	}
	sim := &simulation{in: in, limits: in.Rules.positionLimits(), acc: newAccumulator(in)}
	for _, team := range in.Teams {
		used := make([]int64, len(in.Rules.Starting))
		for p, position := range in.Rules.Starting {
			used[p] = team.Used[position]
		}
		sim.used = append(sim.used, used)
	}
	return sim, nil
}

// resolve groups each team's starts by day and keeps those the forecast
// has draws for; the others count as nothing and are reported. A player's
// club games are the same in every chunk.
func (s *simulation) resolve(games forecast.GameDraws) {
	s.plans = make([][]planDay, len(s.in.Teams))
	s.coverage = make([]TeamCoverage, len(s.in.Teams))
	for t, team := range s.in.Teams {
		s.coverage[t].Starts = len(team.Starts)
		var day *planDay
		var date time.Time
		for _, start := range team.Starts {
			g := slices.Index(games.Players[start.NHLPlayerID].GameIDs, start.GameID)
			if start.NHLPlayerID == 0 || g < 0 {
				s.coverage[t].UnforecastStarts = append(s.coverage[t].UnforecastStarts, start)
				continue
			}
			if day == nil || !start.Date.Equal(date) {
				s.plans[t] = append(s.plans[t], planDay{})
				day, date = &s.plans[t][len(s.plans[t])-1], start.Date
			}
			p, _ := s.in.Rules.position(start.Slot)
			day.starts = append(day.starts, planStart{nhlID: start.NHLPlayerID, game: g, kind: start.Kind})
			day.positions = append(day.positions, p)
		}
	}
	s.resolved = true
}

// addChunk plays the draws of one chunk.
func (s *simulation) addChunk(games forecast.GameDraws) error {
	if s.draws+games.Draws > s.in.Draws {
		return fmt.Errorf("%w: %d draws played, %d more exceed %d", ErrInvalidInput, s.draws, games.Draws, s.in.Draws)
	}
	for id, player := range games.Players {
		for g, lines := range player.Lines {
			if len(lines) != games.Draws {
				return fmt.Errorf("%w: player %d has %d draws of game %d, want %d", ErrInvalidInput, id, len(lines), player.GameIDs[g], games.Draws)
			}
		}
	}
	if !s.resolved {
		s.resolve(games)
	}
	d := newDrawer(s, games)
	for k := range games.Draws {
		s.acc.add(s.in.Rules, d.draw(k))
	}
	s.draws += games.Draws
	return nil
}

func (s *simulation) finish() (Odds, error) {
	if s.draws != s.in.Draws {
		return Odds{}, fmt.Errorf("%w: %d of %d draws played", ErrInvalidInput, s.draws, s.in.Draws)
	}
	odds := s.acc.finish(s.in)
	for t := range odds.Teams {
		odds.Teams[t].Coverage = s.coverage[t]
	}
	return odds, nil
}

// drawer plays the draws of one chunk: sources[t][d][i] are the lines over
// the chunk's draws of team t's start i on its day d; the rest is scratch
// space.
type drawer struct {
	sim     *simulation
	sources [][][][]forecast.Line
	used    []int64
	open    []bool
	games   []int64
	lines   []forecast.Line
}

// gamesPlayedIndex is the forecast.Line index of games played.
var gamesPlayedIndex = func() int {
	var probe forecast.Line
	probe.Set(projection.StatGamesPlayed, 1)
	return slices.Index(probe[:], 1)
}()

func newDrawer(s *simulation, games forecast.GameDraws) *drawer {
	d := &drawer{sim: s, sources: make([][][][]forecast.Line, len(s.plans)),
		used: make([]int64, len(s.limits)), open: make([]bool, len(s.limits))}
	for t, days := range s.plans {
		d.sources[t] = make([][][]forecast.Line, len(days))
		for i, day := range days {
			d.sources[t][i] = make([][]forecast.Line, len(day.starts))
			for j, start := range day.starts {
				d.sources[t][i][j] = games.Players[start.nhlID].Lines[start.game]
			}
		}
	}
	return d
}

// drawResult is every team's final totals, games counted per position and
// games lost to the limits in one draw.
type drawResult struct {
	totals []matchupodds.Totals
	used   [][]int64
	lost   []int64
}

// draw plays draw k of the chunk for every team.
func (d *drawer) draw(k int) drawResult {
	n := len(d.sim.in.Teams)
	result := drawResult{totals: make([]matchupodds.Totals, n), used: make([][]int64, n), lost: make([]int64, n)}
	for t, team := range d.sim.in.Teams {
		totals := team.Current
		copy(d.used, d.sim.used[t])
		for i, day := range d.sim.plans[t] {
			d.lines, d.games = d.lines[:0], d.games[:0]
			for _, source := range d.sources[t][i] {
				line := source[k]
				d.lines = append(d.lines, line)
				d.games = append(d.games, int64(line[gamesPlayedIndex]))
			}
			result.lost[t] += limitDay(d.sim.limits, d.used, d.open, day.positions, d.games, func(j int) {
				totals.AddLine(day.starts[j].kind, d.lines[j])
			})
		}
		result.totals[t] = totals
		result.used[t] = slices.Clone(d.used)
	}
	return result
}
