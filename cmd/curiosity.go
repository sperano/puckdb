package cmd

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/curiosity"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

var curiosityFlagGroups = []*config.FlagGroup{&config.PostgresFlags, &config.CuriosityFlags}

func cmdCuriosity() *cobra.Command {
	command := &cobra.Command{Use: "curiosity", Short: "Historical curiosity engine aggregates"}
	command.AddCommand(cmdCuriosityRefreshStreaks())
	return command
}

func cmdCuriosityRefreshStreaks() *cobra.Command {
	command := &cobra.Command{
		Use:   "refresh-streaks",
		Short: "Rebuild the stored player streaks of a range of seasons (the NHL season import rebuilds its own)",
		Args:  cobra.NoArgs, PreRunE: bindFlagsPreRunE(curiosityFlagGroups...),
		RunE: func(command *cobra.Command, _ []string) error {
			from, to, err := curiositySeasonRange(viper.GetInt(config.FlagCuriosityFromSeason),
				viper.GetInt(config.FlagCuriosityToSeason), time.Now())
			if err != nil {
				return err
			}
			pool, err := openPGXPool(command.Context())
			if err != nil {
				return fmt.Errorf("open database pool: %w", err)
			}
			defer pool.Close()
			return runCuriosityRefresh(command.Context(), command.OutOrStdout(), curiosity.NewPGStore(pool), from, to)
		},
	}
	config.InitFlags(command.Flags(), curiosityFlagGroups...)
	return command
}

// curiositySeasonRange validates a start-year range; to 0 is the current
// season.
func curiositySeasonRange(from, to int, now time.Time) (int, int, error) {
	if to == 0 {
		to = curiosity.CurrentSeason(now) / curiositySeasonIDYears
	}
	if !curiosity.ValidSeason(curiosity.SeasonID(from)) || !curiosity.ValidSeason(curiosity.SeasonID(to)) || from > to {
		return 0, 0, fmt.Errorf("--%s %d and --%s %d are not an ordered range of season start years from %d",
			config.FlagCuriosityFromSeason, from, config.FlagCuriosityToSeason, to, config.DefaultCuriosityFromSeason)
	}
	return from, to, nil
}

// curiositySeasonIDYears turns a season ID into its start year.
const curiositySeasonIDYears = 10000

// streakRefresher rebuilds one season's streaks (curiosity.PGStore).
type streakRefresher interface {
	RefreshStreaks(ctx context.Context, season int) ([]curiosity.StreakBuild, error)
}

// runCuriosityRefresh rebuilds every season of the range in order, one line
// per season and game type, stopping at the first failure.
func runCuriosityRefresh(ctx context.Context, w io.Writer, store streakRefresher, from, to int) error {
	for year := from; year <= to; year++ {
		builds, err := store.RefreshStreaks(ctx, curiosity.SeasonID(year))
		if err != nil {
			return err
		}
		for _, b := range builds {
			note := ""
			if b.Superseded {
				note = " (not saved: a build of newer data is stored)"
			}
			if _, err := fmt.Fprintf(w, "%d %s: %d final games, %d without box score, %d streaks%s\n",
				b.Season, b.GameType, b.FinalGames, b.GamesWithoutBoxScore, b.Streaks, note); err != nil {
				return err
			}
		}
	}
	return nil
}
