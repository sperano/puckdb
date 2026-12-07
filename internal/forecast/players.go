package forecast

import (
	"cmp"
	"maps"
	"math"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/projection"
)

// availability is a player's decayed count of his club's recent games he
// played (a goalie: started) and missed.
type availability struct {
	played float64
	missed float64
}

// clubGames indexes the games played before the cutoff by club, newest
// first.
type clubGames map[int64][]Game

func newClubGames(played []Game) clubGames {
	index := clubGames{}
	for _, g := range played {
		index[g.HomeTeamID] = append(index[g.HomeTeamID], g)
		index[g.AwayTeamID] = append(index[g.AwayTeamID], g)
	}
	for _, games := range index {
		slices.SortFunc(games, newerGame)
	}
	return index
}

func newerGame(a, b Game) int {
	if c := b.Date.Compare(a.Date); c != 0 {
		return c
	}
	return cmp.Compare(b.ID, a.ID)
}

// availability weighs the club's games since since, newest first, by a
// half-life in games, counting those in took as played.
func (c clubGames) availability(cfg Config, team int64, since time.Time, took map[int64]bool) availability {
	var result availability
	index := 0
	for _, g := range c[team] {
		if g.Date.Before(since) {
			break
		}
		weight := math.Pow(0.5, float64(index)/cfg.AvailabilityHalfLifeGames)
		if took[g.ID] {
			result.played += weight
		} else {
			result.missed += weight
		}
		index++
	}
	return result
}

// history is what one player's in-season rows say: his latest club, the
// date of his first game of his current stint with it when he played for
// another club this season (zero otherwise), his latest position and the
// games counted as taken (played, or started for a goalie).
type history struct {
	kind        projection.PlayerKind
	team        int64
	position    string
	since       time.Time
	took        map[int64]bool
	games       int
	latest      time.Time
	latestID    int64
	appearances []appearance
	skater      skaterTotals
	goalie      goalieTotals
}

// appearance is one in-season row: the game, its date and the club.
type appearance struct {
	date   time.Time
	gameID int64
	team   int64
}

func (h *history) see(kind projection.PlayerKind, gameID, team int64, date time.Time, position string) {
	h.kind = kind
	h.games++
	h.appearances = append(h.appearances, appearance{date: date, gameID: gameID, team: team})
	if date.After(h.latest) || (date.Equal(h.latest) && gameID > h.latestID) {
		h.latest, h.latestID, h.team, h.position = date, gameID, team, position
	}
}

// finish sets since to the first game of the latest club's current stint:
// the run of the newest appearances with that club, back to his last game
// for another club. A club's games while he played elsewhere are not his
// to miss, so a player back with a club he left counts only the games
// since he returned.
func (h *history) finish() {
	slices.SortFunc(h.appearances, func(a, b appearance) int {
		if c := a.date.Compare(b.date); c != 0 {
			return c
		}
		return cmp.Compare(a.gameID, b.gameID)
	})
	for i := len(h.appearances) - 1; i >= 0; i-- {
		if h.appearances[i].team != h.team {
			h.since = h.appearances[i+1].date
			return
		}
	}
}

func newHistory() *history {
	return &history{took: map[int64]bool{}}
}

// histories reads every in-season row into one history per player.
func histories(input Input) map[int64]*history {
	result := map[int64]*history{}
	get := func(id int64) *history {
		if result[id] == nil {
			result[id] = newHistory()
		}
		return result[id]
	}
	for _, g := range input.Skaters {
		h := get(g.PlayerID)
		h.see(projection.PlayerKindSkater, g.GameID, g.TeamID, g.Date, g.Position)
		h.took[g.GameID] = true
		h.skater.add(g)
	}
	for _, g := range input.Goalies {
		h := get(g.PlayerID)
		h.see(projection.PlayerKindGoalie, g.GameID, g.TeamID, g.Date, "G")
		if g.Started {
			h.took[g.GameID] = true
		}
		h.goalie.add(g)
	}
	for _, h := range result {
		h.finish()
	}
	return result
}

// player is one forecast player with his posterior.
type player struct {
	id       int64
	kind     projection.PlayerKind
	position string
	team     int64
	source   PriorSource
	games    int
	skater   skaterPosterior
	goalie   goaliePosterior
	// The prior, availability and history behind the posterior, for the
	// evaluation's baselines.
	skaterPrior skaterPrior
	goaliePrior goaliePrior
	avail       availability
	paceAvail   availability
	history     *history
}

// buildPlayers assembles the forecast players, sorted by ID: every player
// with an in-season game or a projection line, on his latest club (else
// the projected one); a player with neither club is counted and skipped.
func buildPlayers(cfg Config, input Input) ([]player, Coverage) {
	seen := histories(input)
	projected := map[int64]projection.PlayerProjection{}
	coverage := Coverage{PlayedGames: len(input.Played), ScheduledGames: len(input.Schedule)}
	for _, p := range input.Prior.Players {
		if p.PlayerID == nil {
			coverage.SkippedNoClub++
			continue
		}
		projected[*p.PlayerID] = p
	}
	ids := map[int64]bool{}
	for id := range seen {
		ids[id] = true
	}
	for id := range projected {
		ids[id] = true
	}
	builder := playerBuilder{cfg: cfg, clubs: newClubGames(input.Played),
		cohorts: buildCohortPriors(input.Prior), seasonGames: input.Prior.Config.SeasonGames()}
	var players []player
	for _, id := range slices.Sorted(maps.Keys(ids)) {
		p, ok := builder.build(id, seen[id], projected[id])
		if !ok {
			coverage.SkippedNoClub++
			continue
		}
		players = append(players, p)
		coverage.count(cfg, p)
	}
	return players, coverage
}

func (c *Coverage) count(cfg Config, p player) {
	c.Players++
	if p.source == PriorCohort {
		c.CohortPrior++
	} else {
		c.ProjectionPrior++
	}
	if p.games < cfg.SparseGames {
		c.Sparse++
	}
}

type playerBuilder struct {
	cfg         Config
	clubs       clubGames
	cohorts     cohortPriors
	seasonGames float64
}

func (b playerBuilder) build(id int64, h *history, proj projection.PlayerProjection) (player, bool) {
	if h == nil {
		h = newHistory()
		h.kind, h.position = proj.Kind, proj.Position
		if proj.TeamID != nil {
			h.team = *proj.TeamID
		}
	}
	if h.team == 0 {
		return player{}, false
	}
	avail := b.clubs.availability(b.cfg, h.team, h.since, h.took)
	p := player{id: id, kind: h.kind, position: h.position, team: h.team, games: h.games, avail: avail, history: h}
	undecayed := b.cfg
	undecayed.AvailabilityHalfLifeGames = math.Inf(1)
	p.paceAvail = b.clubs.availability(undecayed, h.team, h.since, h.took)
	projectedSameKind := proj.PlayerID != nil && proj.Kind == h.kind
	if h.kind == projection.PlayerKindGoalie {
		prior, ok := goaliePriorFrom(proj, b.seasonGames)
		if !ok || !projectedSameKind {
			prior = b.cohorts.goalie
		}
		p.source, p.goaliePrior = prior.source, prior
		p.goalie = newGoaliePosterior(b.cfg, prior, h.goalie, avail)
		return p, true
	}
	prior, ok := skaterPriorFrom(proj, b.seasonGames)
	if !ok || !projectedSameKind {
		prior = b.cohorts.skaters[cohortOf(h.kind, h.position)]
	}
	p.source, p.skaterPrior = prior.source, prior
	p.skater = newSkaterPosterior(b.cfg, prior, h.skater, avail)
	return p, true
}
