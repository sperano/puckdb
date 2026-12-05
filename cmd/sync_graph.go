package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// stepState is where one step of a sync run stands.
type stepState int

const (
	stepDisabled stepState = iota // not selected for this sync
	stepPending
	stepRunning
	stepSucceeded
	stepFailed
	stepSkipped  // a prerequisite failed or was skipped
	stepCanceled // ended by the interrupt
)

// errSyncInterrupted is the error of a step whose own run the interrupt
// ended.
var errSyncInterrupted = errors.New("workflow canceled by user")

// errSyncNotStarted is the error of a step the interrupt kept from starting
// its own run: it reached its start once the cancellation began, or was
// still waiting for another run of its workflow.
var errSyncNotStarted = errors.New("workflow not started, sync interrupted")

// effectiveDeps returns, for every step, the indexes of the enabled steps it
// waits for: its deps, a disabled dep replaced by that dep's own, so a
// disabled step keeps the order of the steps around it without blocking
// them. Every dep must name an earlier step, which makes the order of steps
// a topological order.
func effectiveDeps(steps []syncStep, enabled map[string]bool) ([][]int, error) {
	index := make(map[string]int, len(steps))
	for i, s := range steps {
		index[s.name] = i
	}
	resolved := make([][]int, len(steps))
	for i, s := range steps {
		var deps []int
		for _, name := range s.deps {
			j, ok := index[name]
			if !ok || j >= i {
				return nil, fmt.Errorf("sync step %s: prerequisite %q is not an earlier step", s.name, name)
			}
			if enabled[name] {
				deps = append(deps, j)
			} else {
				deps = append(deps, resolved[j]...)
			}
		}
		slices.Sort(deps)
		resolved[i] = slices.Compact(deps)
	}
	return resolved, nil
}

// stepResult is a finished step's outcome, sent by its goroutine.
type stepResult struct {
	index int
	err   error
}

// syncGraph runs one sync's steps, each once its prerequisites succeeded.
// Its fields other than results are only touched by runSyncGraph's
// goroutine.
type syncGraph struct {
	ctx     context.Context
	board   *syncBoard
	sync    *syncState
	monitor monitorConfig
	steps   []syncStep
	deps    [][]int
	states  []stepState
	running int
	results chan stepResult
	errs    []error
}

// runSyncGraph runs the enabled steps, each as soon as every enabled step it
// depends on (effectiveDeps) succeeded, all on one progress display on out.
// A failed step skips the steps depending on it and the others go on; once
// ctx is done no step starts. It returns every failure, and the steps
// skipped or never started, joined.
func runSyncGraph(ctx context.Context, out io.Writer, state *syncState, steps []syncStep,
	enabled map[string]bool, monitor monitorConfig) error {
	deps, err := effectiveDeps(steps, enabled)
	if err != nil {
		return err
	}
	g := &syncGraph{
		ctx: ctx, sync: state, monitor: monitor, steps: steps, deps: deps,
		states:  make([]stepState, len(steps)),
		results: make(chan stepResult),
	}
	for i, s := range steps {
		if enabled[s.name] {
			g.states[i] = stepPending
		}
	}
	if !slices.Contains(g.states, stepPending) {
		return nil
	}
	g.board = newSyncBoard(out)
	defer g.board.Close()

	for g.dispatch(); g.running > 0; g.dispatch() {
		g.finish(<-g.results)
	}
	return g.result()
}

// dispatch starts every pending step whose prerequisites all succeeded and
// skips those with a prerequisite that failed or was skipped; once ctx is
// done it does neither. Steps come in topological order, so one pass
// settles a whole chain of skips.
func (g *syncGraph) dispatch() {
	if g.ctx.Err() != nil || g.sync.interrupted() {
		// Interrupted: the steps left are reported as not started, not
		// skipped by the failures the interrupt caused.
		return
	}
	for i := range g.steps {
		if g.states[i] != stepPending {
			continue
		}
		if d, ok := g.unsuccessfulDep(i); ok {
			g.states[i] = stepSkipped
			g.board.Println(fmt.Sprintf("- %s skipped: %s did not succeed", g.steps[i].label, g.steps[d].label))
			continue
		}
		if g.depsSucceeded(i) {
			g.start(i)
		}
	}
}

// unsuccessfulDep returns a prerequisite of step i that failed or was
// skipped.
func (g *syncGraph) unsuccessfulDep(i int) (int, bool) {
	for _, d := range g.deps[i] {
		if g.states[d] == stepFailed || g.states[d] == stepSkipped {
			return d, true
		}
	}
	return 0, false
}

func (g *syncGraph) depsSucceeded(i int) bool {
	for _, d := range g.deps[i] {
		if g.states[d] != stepSucceeded {
			return false
		}
	}
	return true
}

func (g *syncGraph) start(i int) {
	g.states[i] = stepRunning
	g.running++
	order := i
	go func() {
		err := g.steps[i].runner().run(g.ctx, func() progressView { return g.board.Slot(order) }, g.sync, g.monitor)
		g.results <- stepResult{index: i, err: err}
	}()
}

func (g *syncGraph) finish(r stepResult) {
	g.running--
	step := g.steps[r.index]
	if r.err == nil {
		g.states[r.index] = stepSucceeded
		return
	}
	if errors.Is(r.err, errSyncNotStarted) {
		// Its own run never started: reported with the steps not dispatched.
		g.states[r.index] = stepPending
		g.board.Println("⊘ " + step.label + " not started")
		return
	}
	if errors.Is(r.err, errSyncInterrupted) {
		// The user's interrupt, not a failure of the step.
		g.states[r.index] = stepCanceled
		g.board.Println("⊘ " + step.label + " canceled")
		return
	}
	g.states[r.index] = stepFailed
	err := fmt.Errorf("%s failed: %w", step.label, r.err)
	g.errs = append(g.errs, err)
	g.board.Println("✗ " + err.Error())
}

// result joins the failures with the steps skipped, those the interrupt
// canceled and those it kept from starting.
func (g *syncGraph) result() error {
	var skipped, canceled, notStarted []string
	for i, s := range g.states {
		switch s {
		case stepSkipped:
			skipped = append(skipped, g.steps[i].name)
		case stepCanceled:
			canceled = append(canceled, g.steps[i].name)
		case stepPending:
			notStarted = append(notStarted, g.steps[i].name)
		}
	}
	errs := g.errs
	if len(skipped) > 0 {
		errs = append(errs, fmt.Errorf("skipped after a failed prerequisite: %s", strings.Join(skipped, ", ")))
	}
	if len(canceled) > 0 {
		errs = append(errs, fmt.Errorf("canceled, sync interrupted: %s", strings.Join(canceled, ", ")))
	}
	if len(notStarted) > 0 {
		errs = append(errs, fmt.Errorf("not started, sync interrupted: %s", strings.Join(notStarted, ", ")))
	}
	return errors.Join(errs...)
}
