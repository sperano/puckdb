// Package tradecompare explains a proposed trade between two teams of one
// Yahoo league for Maurice: it loads the trade's scenario (internal/trade)
// with the clubs' cached schedules, forecasts the horizon's games
// (internal/forecast, from the season's preseason projection and its games
// so far), evaluates both teams' category and roster consequences
// (internal/tradeeval), and repeats the evaluation over other horizons and
// without replacements, so the answer says how much it depends on them. It
// reports every reason to doubt the result (stale rosters, games or
// schedules, players without a forecast) and recommends only: nothing is
// proposed to or submitted on Yahoo.
package tradecompare

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/planner"
	"github.com/sperano/puckdb/internal/projection"
	"github.com/sperano/puckdb/internal/trade"
	"github.com/sperano/puckdb/internal/tradeeval"
)

// Horizon bounds of a request, in fantasy days from the current one.
const (
	DefaultHorizonDays = 14
	MaxHorizonDays     = 56
)

// SensitivityHorizonDays are the other horizons each comparison is repeated
// over (those different from the request's).
var SensitivityHorizonDays = []int{7, 14, 28}

// DefaultDraws is the forecast draws of a comparison: fewer than the
// forecast's default, so the horizon's forecast and the one simulation whose
// per-game draws every variant reads stay fast enough for a chat turn.
const DefaultDraws = 500

// MaxConcurrentComparisons bounds the comparisons a Service from NewService
// runs at once: each simulates the horizon, seconds of CPU.
const MaxConcurrentComparisons = 2

// ErrInvalidRequest means the request is unusable.
var ErrInvalidRequest = errors.New("invalid trade comparison request")

// ErrNoProjection means the season has no preseason projection to forecast
// from.
var ErrNoProjection = errors.New("no preseason projection")

// TeamRequest is one side of a trade: the team, the Yahoo player IDs it
// sends and those it drops to make room.
type TeamRequest struct {
	TeamID int
	Sends  []int
	Drops  []int
}

// Request names a trade between two teams of an imported league.
type Request struct {
	Season, LeagueID int
	Teams            [2]TeamRequest
	// HorizonDays is the evaluation horizon from the current fantasy day,
	// 1 to MaxHorizonDays.
	HorizonDays int
	Now         time.Time
}

// PoolPlayer is a player of the league's pool, as the report names him.
type PoolPlayer struct {
	YahooPlayerID int
	NHLPlayerID   int64
	Name          string
	Team          string
	Positions     []string
}

// Source is what Service reads; PGSource reads PostgreSQL and the cached
// club schedules.
type Source interface {
	// Constraints are the league's planner rules.
	Constraints(ctx context.Context, season, leagueID int) (planner.Constraints, error)
	LoadTrade(ctx context.Context, req trade.Request) (trade.Loaded, error)
	// Pool is the league's player pool with each player's NHL match.
	Pool(ctx context.Context, leagueKey string) ([]PoolPlayer, error)
	// Prior is the season's preseason projection (season = NHL season ID);
	// ErrNoProjection when there is none.
	Prior(ctx context.Context, season int) (projection.Snapshot, error)
	// Season is the season's completed regular-season games so far.
	Season(ctx context.Context, season int) (forecast.SeasonData, error)
}

// Service compares trades.
type Service struct {
	Source Source
	// Draws overrides DefaultDraws when positive.
	Draws int
	// slots bounds the comparisons running at once; nil leaves them
	// unbounded.
	slots chan struct{}
}

// NewService returns a Service running at most MaxConcurrentComparisons
// comparisons at once; a further one waits for a slot or its context.
func NewService(source Source) *Service {
	return &Service{Source: source, slots: make(chan struct{}, MaxConcurrentComparisons)}
}

// acquire takes a comparison slot; release gives it back.
func (s Service) acquire(ctx context.Context) (release func(), err error) {
	if s.slots == nil {
		return func() {}, nil
	}
	select {
	case s.slots <- struct{}{}:
		return func() { <-s.slots }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Variant is the requested trade evaluated over another horizon or without
// replacements.
type Variant struct {
	HorizonDays  int
	Replacements bool
	Status       trade.Status
	// Err is why the variant could not be evaluated; Teams is then empty.
	Err   string
	Teams [2]VariantTeam
}

// VariantTeam is one team's outcome in a variant.
type VariantTeam struct {
	Value        tradeeval.ValueOutcome
	Categories   []tradeeval.CategoryOutcome
	Replacements int
}

// Warning is one reason to doubt the comparison, with a stable code.
type Warning struct {
	Code    string
	Message string
}

// Report is a trade's comparison.
type Report struct {
	Season, LeagueID int
	LeagueKey        string
	Now              time.Time
	Teams            [2]TeamRequest
	HorizonDays      int
	// Blocking lists the league rules the planner cannot use; when it is
	// not empty nothing below Issues is set.
	Blocking []planner.RuleIssue
	Issues   []planner.RuleIssue
	// Scenario is the requested horizon's scenario.
	Scenario trade.Scenario
	// Evaluation is the requested horizon's evaluation; nil when the
	// scenario cannot be evaluated (NotEvaluable says why).
	Evaluation   *tradeeval.Evaluation
	NotEvaluable string
	Sensitivity  []Variant
	RosterDates  [2]time.Time
	// PoolRosterDate is the league roster day the replacements are read
	// against; zero when none is imported.
	PoolRosterDate time.Time
	Schedule       planner.ScheduleCoverage
	// LatestGame is the latest completed regular-season game the forecast
	// read; Cutoff the day before which it reads games.
	LatestGame, Cutoff time.Time
	Projection         ProjectionInfo
	Forecast           forecast.Coverage
	WeightNotes        []string
	Warnings           []Warning
	Players            map[int]PoolPlayer
}

// ProjectionInfo describes the preseason projection the forecast starts
// from.
type ProjectionInfo struct {
	AsOf    time.Time
	Players int
}

// Compare evaluates the trade over the requested horizon and its
// sensitivity variants. A league whose rules block planning returns a
// report with those Blocking rules and the other rule Issues, and no
// scenario or evaluation; an infeasible trade, or one with no processing
// day, one with its scenario and no evaluation. It waits for a comparison
// slot (NewService) and stops before any simulation once ctx ends.
func (s Service) Compare(ctx context.Context, req Request) (Report, error) {
	if req.HorizonDays < 1 || req.HorizonDays > MaxHorizonDays {
		return Report{}, fmt.Errorf("%w: horizon of %d days is outside 1..%d", ErrInvalidRequest, req.HorizonDays, MaxHorizonDays)
	}
	release, err := s.acquire(ctx)
	if err != nil {
		return Report{}, err
	}
	defer release()
	c, err := s.Source.Constraints(ctx, req.Season, req.LeagueID)
	if err != nil {
		return Report{}, err
	}
	report := Report{Season: req.Season, LeagueID: req.LeagueID, LeagueKey: c.LeagueKey, Now: req.Now,
		Teams: req.Teams, HorizonDays: req.HorizonDays}
	report.Issues, report.Blocking = splitIssues(c.Issues)
	if len(report.Blocking) > 0 {
		return report, nil
	}
	today := c.FantasyDay(req.Now)
	loaded, err := s.Source.LoadTrade(ctx, tradeRequest(req, today, longestHorizon(req.HorizonDays)))
	if err != nil {
		return Report{}, err
	}
	report.RosterDates, report.PoolRosterDate, report.Schedule = loaded.RosterDates, loaded.ReplacementRosterDate, loaded.Schedule
	base, err := buildScenario(loaded, req.HorizonDays, today)
	if err != nil {
		return Report{}, err
	}
	report.Scenario = base
	if base.Status == trade.StatusInfeasible || base.ProcessDay.IsZero() {
		report.NotEvaluable = notEvaluableReason(base)
		report.Warnings = report.warnings(today)
		return report, nil
	}
	in, err := s.evaluationInput(ctx, loaded, &report, today)
	if err != nil {
		return Report{}, err
	}
	evaluation, variants, err := evaluateAll(loaded.Constraints, base, horizonVariants(loaded, req.HorizonDays, today), in)
	if err != nil {
		return Report{}, err
	}
	report.Evaluation, report.Sensitivity = &evaluation, variants
	report.Warnings = report.warnings(today)
	return report, nil
}

func tradeRequest(req Request, today time.Time, days int) trade.Request {
	r := trade.Request{Season: req.Season, LeagueID: req.LeagueID, From: today, To: lastDay(today, days), Now: req.Now}
	for i, team := range req.Teams {
		r.Teams[i] = trade.TeamRequest{TeamID: team.TeamID, Sends: team.Sends, Drops: team.Drops}
	}
	return r
}

// longestHorizon is the longest horizon a comparison evaluates: the
// requested one or a sensitivity horizon.
func longestHorizon(requested int) int {
	return max(requested, slices.Max(SensitivityHorizonDays))
}

func lastDay(from time.Time, days int) time.Time {
	return from.AddDate(0, 0, days-1)
}

// buildScenario builds the loaded trade's scenario over its first days.
func buildScenario(loaded trade.Loaded, days int, today time.Time) (trade.Scenario, error) {
	in := loaded.Input
	in.To = lastDay(today, days)
	return trade.Build(loaded.Constraints, loaded.Rules, in)
}

func notEvaluableReason(s trade.Scenario) string {
	if s.Status == trade.StatusInfeasible {
		return "the trade is infeasible: see the scenario's problems"
	}
	return "the trade's processing day is unknown: see the scenario's problems"
}

func splitIssues(issues []planner.RuleIssue) (other, blocking []planner.RuleIssue) {
	for _, issue := range issues {
		if issue.Blocking {
			blocking = append(blocking, issue)
		} else {
			other = append(other, issue)
		}
	}
	return other, blocking
}
