package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/sperano/puckdb/internal/config"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/spf13/cobra"
)

// Output formats of `puckdb sim batch report`.
const (
	simReportFormatMarkdown = "markdown"
	simReportFormatJSON     = "json"
)

func cmdSimBatchReport() *cobra.Command {
	var registeredAt, format string
	cmd := &cobra.Command{
		Use:   "report <batch-id>",
		Short: "Report a batch: outcomes, variability, costs, tool usage, ablations and memory leakage",
		Long: `Report an experiment batch (GraphQL simExperimentReport): final roto
points per arm and variant with SD and 95% interval, arm contrasts paired
within each pool, variant ablations paired by season, seed and draft
rotation (research tool ablations named), inference cost with unknown
costs counted apart, tool usage, every run left out of the results, the
historical LLM memory leakage assessment and the prospective protocol.

  --registered-at   RFC 3339 time the spec was frozen, recorded outside
                    puckdb (default: the batch's creation); a result is
                    prospective only when its pool's first simulated day
                    (draft included) came after that day. Not verified.
  --format          markdown (default) or json`,
		Args:    cobra.ExactArgs(1),
		PreRunE: bindFlagsPreRunE(simClientFlagGroups...),
		RunE: func(cmd *cobra.Command, args []string) error {
			id, err := parseBatchID(args[0])
			if err != nil {
				return err
			}
			if format != simReportFormatMarkdown && format != simReportFormatJSON {
				return fmt.Errorf("--format must be %s or %s, got %q", simReportFormatMarkdown, simReportFormatJSON, format)
			}
			client, err := getGraphQLClient()
			if err != nil {
				return err
			}
			var reg *string
			if cmd.Flags().Changed("registered-at") {
				reg = &registeredAt
			}
			rep, err := client.SimExperimentReport(cmd.Context(), id, reg)
			if err != nil {
				return fmt.Errorf("report: %w", err)
			}
			return writeSimReport(cmd.OutOrStdout(), rep, format)
		},
	}
	cmd.Flags().StringVar(&registeredAt, "registered-at", "", "RFC 3339 time the spec was frozen (default: the batch's creation)")
	cmd.Flags().StringVar(&format, "format", simReportFormatMarkdown, "Output format: markdown or json")
	config.InitFlags(cmd.Flags(), simClientFlagGroups...)
	return cmd
}

// writeSimReport prints the report in format.
func writeSimReport(w io.Writer, rep *model.SimExperimentReport, format string) error {
	text := rep.Markdown
	if format == simReportFormatJSON {
		text = rep.JSON + "\n"
	}
	_, err := io.WriteString(w, text)
	return err
}

// SimExperimentReport reads one batch's report; a null report (an
// unknown batch) is an error.
func (c *GraphQLClient) SimExperimentReport(ctx context.Context, id int, registeredAt *string) (*model.SimExperimentReport, error) {
	resp, err := c.execute(ctx, `query($id: Int!, $registeredAt: String) {
		simExperimentReport(id: $id, registeredAt: $registeredAt) { batchId version retrospective markdown json } }`,
		map[string]any{"id": id, "registeredAt": registeredAt})
	if err != nil {
		return nil, err
	}
	var data struct {
		Report *model.SimExperimentReport `json:"simExperimentReport"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		return nil, fmt.Errorf("parse simExperimentReport response: %w", err)
	}
	if data.Report == nil {
		return nil, fmt.Errorf("simExperimentReport returned no report (unknown batch id?)")
	}
	return data.Report, nil
}
