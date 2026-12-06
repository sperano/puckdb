package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/replay"
	"github.com/spf13/cobra"
)

// replayFlagGroups lists every flag group `replay timeline` exposes.
var replayFlagGroups = []*config.FlagGroup{
	&config.PostgresFlags,
}

func cmdReplay() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "replay",
		Short: "Game replay data",
	}
	cmd.AddCommand(cmdReplayTimeline())
	return cmd
}

func cmdReplayTimeline() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "timeline <game id>",
		Short: "Print one game's normalized replay timeline as JSON",
		Long: `Print one game's normalized replay timeline (internal/replay) as JSON:
periods with their clock bounds, events in order with locations, running
score and highlight status, merged shifts, on-ice segments, the shootout,
and the gaps and data issues found while building it.`,
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(replayFlagGroups...),
		RunE:    runReplayTimeline,
	}
	config.InitFlags(cmd.Flags(), replayFlagGroups...)
	return cmd
}

func runReplayTimeline(cmd *cobra.Command, args []string) error {
	gameID, err := parseGameID(args[0])
	if err != nil {
		return err
	}
	ctx := cmd.Context()
	pool, err := openPGXPool(ctx)
	if err != nil {
		return fmt.Errorf("open database pool: %w", err)
	}
	defer pool.Close()

	timeline, err := replay.NewPGStore(pool).Timeline(ctx, gameID)
	if err != nil {
		return err
	}
	return writeTimeline(cmd.OutOrStdout(), timeline)
}

// parseGameID accepts a positive NHL game ID.
func parseGameID(arg string) (int64, error) {
	id, err := strconv.ParseInt(arg, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("game id %q: want a positive integer", arg)
	}
	return id, nil
}

func writeTimeline(w io.Writer, t replay.Timeline) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(t)
}
