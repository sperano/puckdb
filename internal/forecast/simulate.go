package forecast

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/sperano/puckdb/internal/projection"
)

// Stream offsets of the samplers sharing one seed: the model's draw d runs
// on stream modelStreamBase+d, an evaluation's baselines and randomized PIT
// on streams of their own, so no two samplers ever share a stream.
const (
	modelStreamBase    uint64 = 0
	baselineStreamBase uint64 = 1 << 32
	pitStream          uint64 = 1 << 33
)

// Simulate draws cfg.Draws joint outcomes of every forecast player over the
// window's schedule and summarizes them. The same config and input always
// give the same result.
func Simulate(cfg Config, input Input) (Result, error) {
	result, _, err := simulate(cfg, input, nil)
	return result, err
}

// SimulateGames is Simulate that also keeps, for each listed player it
// forecasts, his line in each of his club's window games in every draw:
// the same draws as Simulate with the same config and input, so a caller
// may pick the players from a Simulate result first. A listed player the
// forecast skips (no club) is absent from the GameDraws.
func SimulateGames(cfg Config, input Input, keep []int64) (Result, GameDraws, error) {
	if keep == nil {
		keep = []int64{}
	}
	return simulate(cfg, input, keep)
}

func simulate(cfg Config, input Input, keep []int64) (Result, GameDraws, error) {
	if err := cfg.Validate(); err != nil {
		return Result{}, GameDraws{}, fmt.Errorf("forecast config: %w", err)
	}
	if err := validateInput(input); err != nil {
		return Result{}, GameDraws{}, err
	}
	players, coverage := buildPlayers(cfg, input)
	plan := newDrawPlan(input.Schedule, players)
	lines := make([][]Line, len(players))
	for i := range lines {
		lines[i] = make([]Line, cfg.Draws)
	}
	acc := newDateAccumulator(plan)
	kept := acc.keep(cfg, plan, keep)
	for d := range cfg.Draws {
		plan.draw(cfg, newSampler(cfg.Seed, modelStreamBase+uint64(d)), d, lines, acc)
	}
	return Result{
		Season: input.Season, Cutoff: input.Cutoff, From: input.From, Through: input.Through,
		Config: cfg, Coverage: coverage,
		Players: summarize(cfg, plan, lines, acc),
		Lines:   lines,
	}, kept, nil
}

// side is one of a player's club games in the window: the game's index in
// drawPlan.games and whether his club is at home.
type side struct {
	game int
	home bool
}

// clubSide is one club's side of a scheduled game: its forecast skaters
// and goalies.
type clubSide struct {
	team    int64
	skaters []member
	goalies []member
}

// drawPlan is the fixed order a draw is simulated in: games sorted by date
// and ID, home side then away, members in player ID order.
type drawPlan struct {
	games   []Game
	players []player
	sides   [][]side      // per player
	clubs   [][2]clubSide // per game: home, away
}

func newDrawPlan(schedule []Game, players []player) *drawPlan {
	games := slices.Clone(schedule)
	slices.SortFunc(games, func(a, b Game) int {
		if c := a.Date.Compare(b.Date); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	plan := &drawPlan{games: games, players: players, sides: make([][]side, len(players)), clubs: make([][2]clubSide, len(games))}
	for g, game := range games {
		plan.clubs[g] = [2]clubSide{{team: game.HomeTeamID}, {team: game.AwayTeamID}}
	}
	for i, p := range players {
		for g := range games {
			for at, club := range plan.clubs[g] {
				if p.team != club.team {
					continue
				}
				m := member{player: i, side: len(plan.sides[i])}
				plan.sides[i] = append(plan.sides[i], side{game: g, home: at == homeSide})
				if p.kind == projection.PlayerKindGoalie {
					plan.clubs[g][at].goalies = append(plan.clubs[g][at].goalies, m)
				} else {
					plan.clubs[g][at].skaters = append(plan.clubs[g][at].skaters, m)
				}
			}
		}
	}
	return plan
}

// Indexes of a game's sides in drawPlan.clubs.
const (
	homeSide = 0
	awaySide = 1
)

// draw simulates draw d: the games' environments, every player's
// parameters, then game by game each side's skaters (simulateClubGame) and
// its starting goalie, whose decision weighs the goals of his own club's
// simulated skaters; a club with no forecast skater scores a
// Poisson(LeagueGoalsPerGame × environment) draw instead.
func (p *drawPlan) draw(cfg Config, s sampler, d int, lines [][]Line, acc *dateAccumulator) {
	params := make([]drawParams, len(p.players))
	for i, pl := range p.players {
		params[i] = drawPlayerParams(s, pl)
	}
	for g := range p.games {
		env := [2]float64{s.meanOneGamma(cfg.TeamGameShape), s.meanOneGamma(cfg.TeamGameShape)}
		var goals [2]int
		for at, club := range p.clubs[g] {
			dressed, scored := simulateClubGame(cfg, s, p, params, club.skaters, env[at], env[1-at])
			goals[at] = scored
			if len(club.skaters) == 0 {
				goals[at] = s.poisson(cfg.LeagueGoalsPerGame * env[at])
			}
			for _, ds := range dressed {
				lines[ds.player][d].add(ds.line)
				acc.add(ds.player, ds.side, d, ds.line)
			}
		}
		for at, club := range p.clubs[g] {
			starter := pickStarter(s, club.goalies, params)
			if starter < 0 {
				continue
			}
			line := simulateStart(s, params[starter].goalie, goals[at], env[1-at])
			m := club.goalies[slices.IndexFunc(club.goalies, func(m member) bool { return m.player == starter })]
			lines[m.player][d].add(line)
			acc.add(m.player, m.side, d, line)
		}
	}
}

// pickStarter picks a club game's starter among its forecast goalies in
// proportion to their drawn start shares; -1 without a forecast goalie or
// when every share is zero.
func pickStarter(s sampler, goalies []member, params []drawParams) int {
	total := 0.0
	for _, m := range goalies {
		total += params[m.player].goalie.startShare
	}
	if total <= 0 {
		return -1
	}
	u := s.uniform() * total
	for _, m := range goalies {
		if u -= params[m.player].goalie.startShare; u < 0 {
			return m.player
		}
	}
	return goalies[len(goalies)-1].player
}

// dateAccumulator sums each player's lines per club game of the window
// over the draws, and counts the draws he played it; for the players kept
// (SimulateGames), it also records each draw's line of each game.
type dateAccumulator struct {
	sums   [][]Line
	played [][]int
	kept   map[int][][]Line // player index -> [side][draw]
}

func newDateAccumulator(plan *drawPlan) *dateAccumulator {
	acc := &dateAccumulator{sums: make([][]Line, len(plan.players)), played: make([][]int, len(plan.players))}
	for i := range plan.players {
		acc.sums[i] = make([]Line, len(plan.sides[i]))
		acc.played[i] = make([]int, len(plan.sides[i]))
	}
	return acc
}

func (a *dateAccumulator) add(player, side, draw int, line Line) {
	a.sums[player][side].add(line)
	if games, ok := a.kept[player]; ok {
		games[side][draw].add(line)
	}
	if line[lineGamesPlayed] > 0 {
		a.played[player][side]++
	}
}
