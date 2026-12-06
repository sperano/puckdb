package cmd

import (
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"text/tabwriter"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/spf13/cobra"
	"sigs.k8s.io/yaml"
)

// `puckdb sim batch` — strategy lab experiment batches (wiki
// puckdb/simulation-experiments.md), all through the API's GraphQL
// endpoint like the rest of `puckdb sim`.

// tabwriter layout of the runs table.
const (
	batchTableMinWidth = 0
	batchTableTabWidth = 0
	batchTablePadding  = 2
)

func cmdSimBatch() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "batch",
		Short: "Strategy lab experiment batches of paired sim pools",
		Long: `Create, inspect, cancel and resume experiment batches: the same arms
(agents) in one pool per season x seed x draft rotation x variant, the
variants of one season, seed and rotation sharing seed and draft order.`,
	}
	cmd.AddCommand(cmdSimBatchCreate(), cmdSimBatchStatus(), cmdSimBatchCancel(), cmdSimBatchResume(), cmdSimBatchReport())
	return cmd
}

func cmdSimBatchCreate() *cobra.Command {
	var configPath string
	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an experiment batch from a YAML config and start it",
		Long: `Create an experiment batch from a YAML config (the
createSimExperimentBatch input; see examples/simbatch-baselines.yaml).
An invalid config is rejected before the API is called, with every bad
field named. Creating a batch whose name exists returns it when the
config is the same, and is refused otherwise.

  seasons, seeds   each listed once; seeds order each day's turns
  draftRotations   1..arms (default: arms, every arm drafts from
                   every position)
  budget           maxCostUsd (whole batch), maxCostUsdPerRun (each
                   pool's cap), maxConcurrentRuns (1-4, default 1),
                   maxAttemptsPerRun (1-5, default 2)
  pool             createSimPool's pool settings, without name, season,
                   dates or cap
  arms             name + agent (createSimPool's agent), at most 12
  variants         name + lineupMode/turnCadence/researchTools
                   overrides, at most 8 (default: one, "default")

A pool starts only while the spend so far plus maxCostUsdPerRun for
every running pool and the one being started fits maxCostUsd; the runs
left when it does not are skipped (run status skipped_budget, batch
status budget_exhausted).`,
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			input, err := loadSimBatchInputFromFile(configPath)
			if err != nil {
				return err
			}
			if err := graph.ValidateCreateSimExperimentBatchInput(*input); err != nil {
				return err
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			batch, err := client.CreateSimExperimentBatch(cmd.Context(), input)
			if err != nil {
				return fmt.Errorf("create batch: %w", err)
			}
			fmt.Fprintf(cmd.OutOrStdout(), "batch_id=%d status=%s\nNext: puckdb sim batch status %d\n", batch.ID, batch.Status, batch.ID)
			return nil
		},
	}
	cmd.Flags().StringVar(&configPath, "config", "", "Path to the batch YAML config (required)")
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

// loadSimBatchInputFromFile reads and strictly decodes a batch config.
func loadSimBatchInputFromFile(path string) (*model.CreateSimExperimentBatchInput, error) {
	if path == "" {
		return nil, fmt.Errorf("--config is required")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	var input model.CreateSimExperimentBatchInput
	if err := yaml.UnmarshalStrict(data, &input); err != nil {
		return nil, fmt.Errorf("decode batch config: %w", err)
	}
	return &input, nil
}

// cmdSimBatchByID builds the status, cancel and resume commands, which
// take a batch id and print the batch.
func cmdSimBatchByID(use, short string, call func(c *GraphQLClient, cmd *cobra.Command, id int) (*model.SimExperimentBatch, error)) *cobra.Command {
	cmd := &cobra.Command{
		Use:     use + " <batch-id>",
		Short:   short,
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseBatchID(args[0])
			if err != nil {
				return err
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			batch, err := call(client, cmd, id)
			if err != nil {
				return fmt.Errorf("%s: %w", use, err)
			}
			renderSimBatch(cmd.OutOrStdout(), batch)
			return nil
		},
	}
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

func cmdSimBatchStatus() *cobra.Command {
	return cmdSimBatchByID("status", "Show a batch, its spend and every run", func(c *GraphQLClient, cmd *cobra.Command, id int) (*model.SimExperimentBatch, error) {
		return c.SimExperimentBatch(cmd.Context(), id)
	})
}

func cmdSimBatchCancel() *cobra.Command {
	return cmdSimBatchByID("cancel", "Cancel a batch: running pools are cancelled, unstarted runs stay pending", func(c *GraphQLClient, cmd *cobra.Command, id int) (*model.SimExperimentBatch, error) {
		return c.CancelSimExperimentBatch(cmd.Context(), id)
	})
}

func cmdSimBatchResume() *cobra.Command {
	return cmdSimBatchByID("resume", "Run a batch's failed, cancelled, skipped and unstarted runs again", func(c *GraphQLClient, cmd *cobra.Command, id int) (*model.SimExperimentBatch, error) {
		return c.ResumeSimExperimentBatch(cmd.Context(), id)
	})
}

// parseBatchID converts the positional batch id.
func parseBatchID(s string) (int, error) {
	id, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("invalid batch-id %q: %w", s, err)
	}
	if id <= 0 || id > math.MaxInt32 {
		return 0, fmt.Errorf("batch-id must be in [1, %d], got %d", math.MaxInt32, id)
	}
	return id, nil
}

// renderSimBatch prints the batch summary, then one line per run when
// the response carried them.
func renderSimBatch(w io.Writer, b *model.SimExperimentBatch) {
	fmt.Fprintf(w, "Batch %d %q\n", b.ID, b.Name)
	fmt.Fprintf(w, "  status:      %s\n", b.Status)
	fmt.Fprintf(w, "  spent:       $%.4f of $%.4f ($%.4f per run, %d at once, %d attempts per run)\n",
		b.SpentUsd, b.MaxCostUsd, b.MaxCostUsdPerRun, b.MaxConcurrentRuns, b.MaxAttemptsPerRun)
	fmt.Fprintf(w, "  spec:        v%d %s (build %s)\n", b.SpecVersion, b.SpecHash, b.BuildVersion)
	if b.Error != "" {
		fmt.Fprintf(w, "  error:       %s\n", b.Error)
	}
	if len(b.Runs) == 0 {
		return
	}
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, batchTableMinWidth, batchTableTabWidth, batchTablePadding, ' ', 0)
	fmt.Fprintln(tw, "RUN\tSEASON\tSEED\tROT\tVARIANT\tSTATUS\tATTEMPTS\tPOOL\tCOST\tERROR")
	for _, r := range b.Runs {
		pool, cost := "-", 0.0
		if r.PoolID != nil {
			pool = strconv.Itoa(*r.PoolID)
		}
		for _, a := range r.AttemptHistory {
			cost += a.CostUsd
		}
		fmt.Fprintf(tw, "%d\t%d\t%d\t%d\t%s\t%s\t%d\t%s\t$%.4f\t%s\n",
			r.RunIndex, r.Season, r.Seed, r.DraftRotation, r.Variant, r.Status, r.Attempts, pool, cost, r.LastError)
	}
	_ = tw.Flush()
}
