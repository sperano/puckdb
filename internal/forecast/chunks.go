package forecast

import (
	"errors"
	"fmt"
)

// ErrInvalidChunk means a chunked simulation was asked for chunks of no
// draws.
var ErrInvalidChunk = errors.New("chunk must hold at least one draw")

// SimulateGamesInChunks is SimulateGames for a caller that consumes the kept
// players' per-game lines draw by draw: it hands them to visit chunk draws
// at a time, so only one chunk of them is ever held (a rest-of-season
// window keeps far more games per player than a week). games.Lines[g][k] of
// a chunk is draw first+k, the same draw SimulateGames' Lines[g][first+k]
// holds with the same config and input. An error from visit stops the
// simulation and is returned.
func SimulateGamesInChunks(cfg Config, input Input, keep []int64, chunk int,
	visit func(first int, games GameDraws) error) (Result, error) {
	if keep == nil {
		keep = []int64{}
	}
	return simulateInChunks(cfg, input, keep, chunk, visit)
}

// simulateInChunks runs the draws chunk at a time, handing visit each
// chunk's kept lines (none with a nil keep).
func simulateInChunks(cfg Config, input Input, keep []int64, chunk int,
	visit func(first int, games GameDraws) error) (Result, error) {
	if err := cfg.Validate(); err != nil {
		return Result{}, fmt.Errorf("forecast config: %w", err)
	}
	if chunk <= 0 {
		return Result{}, fmt.Errorf("%w, got %d", ErrInvalidChunk, chunk)
	}
	if err := validateInput(input); err != nil {
		return Result{}, err
	}
	players, coverage := buildPlayers(cfg, input)
	plan := newDrawPlan(input.Schedule, players)
	lines := make([][]Line, len(players))
	for i := range lines {
		lines[i] = make([]Line, cfg.Draws)
	}
	acc := newDateAccumulator(plan)
	for first := 0; first < cfg.Draws; first += chunk {
		n := min(chunk, cfg.Draws-first)
		acc.first = first
		kept := acc.keep(n, plan, keep)
		for d := first; d < first+n; d++ {
			plan.draw(cfg, newSampler(cfg.Seed, modelStreamBase+uint64(d)), d, lines, acc)
		}
		if err := visit(first, kept); err != nil {
			return Result{}, err
		}
	}
	return newResult(cfg, input, coverage, plan, lines, acc), nil
}
