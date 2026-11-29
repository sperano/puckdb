package shared

import (
	"errors"
	"fmt"

	"github.com/sperano/puckdb/internal/config"
	"go.temporal.io/sdk/log"
	"go.temporal.io/sdk/workflow"
)

// SnapshotConfig resolves a workflow's configuration once per execution and
// records the result in history, so a replay after a worker restart reuses the
// recorded value instead of re-reading process-local settings (viper flags,
// YAML files) that may have changed. Anything that shapes the command sequence
// (concurrency, batch sizes, which leagues to fetch) must go through here.
//
// load runs inside workflow.SideEffect and is never re-run on replay.
// Call it once per execution; ContinueAsNew runs are new executions and must
// either snapshot again or carry the value in their input.
func SnapshotConfig[T any](ctx workflow.Context, load func() T) (T, error) {
	var cfg T
	encoded := workflow.SideEffect(ctx, func(workflow.Context) any { return load() })
	if err := encoded.Get(&cfg); err != nil {
		return cfg, fmt.Errorf("decode config snapshot: %w", err)
	}
	return cfg, nil
}

// SnapshotConfigInt is SnapshotConfig for a single ResolveConfigInt value.
func SnapshotConfigInt(ctx workflow.Context, logger log.Logger, p ConfigIntParam, override *int) (int, error) {
	return SnapshotConfig(ctx, func() int { return ResolveConfigInt(logger, p, override) })
}

// YahooSeasonsSnapshot is the recorded outcome of config.GetYahooSeasonsConfig,
// shaped so it round-trips through the history data converter: a load failure
// is carried as a string rather than an error value.
type YahooSeasonsSnapshot struct {
	// Seasons is the loaded map; nil when Yahoo is not configured or loading failed.
	Seasons config.YahooSeasonsMap `json:"seasons,omitempty"`
	// Err is the load failure message. Empty on success and when Yahoo is
	// simply not configured (config.ErrYahooNotConfigured), which is not a failure.
	Err string `json:"err,omitempty"`
}

// LoadYahooSeasonsSnapshot reads the Yahoo seasons config into a snapshot.
func LoadYahooSeasonsSnapshot() YahooSeasonsSnapshot {
	seasons, err := config.GetYahooSeasonsConfig()
	switch {
	case errors.Is(err, config.ErrYahooNotConfigured):
		return YahooSeasonsSnapshot{}
	case err != nil:
		return YahooSeasonsSnapshot{Err: err.Error()}
	}
	return YahooSeasonsSnapshot{Seasons: seasons}
}

// LoadError returns the recorded load failure, or nil when loading succeeded
// or Yahoo is not configured.
func (s YahooSeasonsSnapshot) LoadError() error {
	if s.Err == "" {
		return nil
	}
	return errors.New(s.Err)
}

// Season returns the Yahoo config for startYear and whether the season is
// configured at all.
func (s YahooSeasonsSnapshot) Season(startYear int) (config.Season, bool) {
	season, ok := s.Seasons[startYear]
	return season, ok
}
