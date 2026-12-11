package rotoodds

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/sperano/puckdb/internal/forecast"
	"github.com/sperano/puckdb/internal/matchupodds"
	"github.com/sperano/puckdb/internal/projection"
)

// finalClockHour is the UTC hour of the clock that reads a completed
// season: the day after its last day, in the afternoon on every North
// American fantasy day zone.
const finalClockHour = 20

// BacktestRequest names a completed season of a league, the clocks of the
// forecasts to score against its final standings, and the current time,
// at which the season must be over.
type BacktestRequest struct {
	Season, LeagueID int
	Now              time.Time
	Clocks           []time.Time
	MaxGamesPerSlot  *int
	Draws            int
	Seed             uint64
}

// BacktestRun is the forecast of one clock, scored.
type BacktestRun struct {
	Now, Today  time.Time
	Outcomes    []Outcome
	Warnings    []Warning
	Calibration Calibration
}

// BacktestReport scores rank forecasts of a completed season: Final is the
// season's final standings (the same rebuild the forecasts start from),
// each run a forecast at one clock, Calibration every run's outcomes
// pooled.
type BacktestReport struct {
	Final       Report
	Runs        []BacktestRun
	Calibration Calibration
}

// Backtest forecasts the league's final standings at each clock and scores
// the forecasts against the standings the season ended with. The season
// must be over; a clock outside it is refused.
func (s Service) Backtest(ctx context.Context, req BacktestRequest) (BacktestReport, error) {
	if len(req.Clocks) == 0 {
		return BacktestReport{}, fmt.Errorf("%w: no clock to forecast at", ErrInvalidRequest)
	}
	memo := &memoForecasts{source: s.Forecasts}
	s.Forecasts = memo
	_, probe, err := s.prepare(ctx, Request{Season: req.Season, LeagueID: req.LeagueID, Now: req.Now,
		MaxGamesPerSlot: req.MaxGamesPerSlot, Draws: 1})
	if err != nil {
		return BacktestReport{}, err
	}
	end := probe.SeasonEnd.AddDate(0, 0, 1).Add(finalClockHour * time.Hour)
	if end.After(req.Now) {
		return BacktestReport{}, fmt.Errorf("league %d season %d ends %s: %w", req.LeagueID, req.Season, probe.SeasonEnd.Format(dateLayout), ErrSeasonNotOver)
	}
	final, err := s.Standings(ctx, Request{Season: req.Season, LeagueID: req.LeagueID, Now: end, MaxGamesPerSlot: req.MaxGamesPerSlot, Draws: 1})
	if err != nil {
		return BacktestReport{}, err
	}
	out := BacktestReport{Final: final}
	var all []Outcome
	for _, clock := range req.Clocks {
		run, err := s.backtestRun(ctx, req, clock, final)
		if err != nil {
			return BacktestReport{}, err
		}
		out.Runs = append(out.Runs, run)
		all = append(all, run.Outcomes...)
	}
	out.Calibration = Calibrate(all)
	return out, nil
}

func (s Service) backtestRun(ctx context.Context, req BacktestRequest, clock time.Time, final Report) (BacktestRun, error) {
	report, err := s.Standings(ctx, Request{Season: req.Season, LeagueID: req.LeagueID, Now: clock,
		MaxGamesPerSlot: req.MaxGamesPerSlot, Draws: req.Draws, Seed: req.Seed})
	if err != nil {
		return BacktestRun{}, err
	}
	if !report.Remaining() || report.Today.Before(report.SeasonStart) {
		return BacktestRun{}, fmt.Errorf("%w: clock %s is outside the season %s to %s", ErrInvalidRequest,
			clock.Format(time.RFC3339), report.SeasonStart.Format(dateLayout), report.SeasonEnd.Format(dateLayout))
	}
	run := BacktestRun{Now: clock, Today: report.Today, Warnings: report.Warnings}
	for t, team := range report.Odds.Teams {
		actual := slices.IndexFunc(final.Odds.Teams, func(o TeamOdds) bool { return o.TeamID == team.TeamID })
		if actual < 0 {
			return BacktestRun{}, fmt.Errorf("team %d of %s is not in the final standings", team.TeamID, report.Today.Format(dateLayout))
		}
		run.Outcomes = append(run.Outcomes, Outcome{Cutoff: report.Today, TeamID: report.Teams[t].TeamID, Forecast: team.Rank,
			Current: team.CurrentPlace, Actual: final.Odds.Teams[actual].CurrentPlace})
	}
	run.Calibration = Calibrate(run.Outcomes)
	return run, nil
}

// memoForecasts loads a season and a preseason projection once for every
// run of a backtest.
type memoForecasts struct {
	source matchupodds.ForecastSource
	mu     sync.Mutex
	priors map[int]projection.Snapshot
	data   map[int]forecast.SeasonData
}

func (m *memoForecasts) LoadPrior(ctx context.Context, cfg projection.Config, season int) (projection.Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if prior, ok := m.priors[season]; ok {
		return prior, nil
	}
	prior, err := m.source.LoadPrior(ctx, cfg, season)
	if err != nil {
		return projection.Snapshot{}, err
	}
	if m.priors == nil {
		m.priors = map[int]projection.Snapshot{}
	}
	m.priors[season] = prior
	return prior, nil
}

func (m *memoForecasts) LoadSeason(ctx context.Context, season int) (forecast.SeasonData, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if data, ok := m.data[season]; ok {
		return data, nil
	}
	data, err := m.source.LoadSeason(ctx, season)
	if err != nil {
		return forecast.SeasonData{}, err
	}
	if m.data == nil {
		m.data = map[int]forecast.SeasonData{}
	}
	m.data[season] = data
	return data, nil
}
