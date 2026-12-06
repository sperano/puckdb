package cmd

import (
	"bytes"
	"context"
	"testing"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGraphQLClient_SimExperimentReport(t *testing.T) {
	t.Parallel()
	srv, lastRequest := recordingGraphQLServer(t, `{"simExperimentReport": {"batchId": 4, "version": 1,
		"retrospective": true, "markdown": "# Strategy lab report\n", "json": "{\"version\":1}"}}`, "")
	reg := "2026-01-02T03:04:05Z"
	rep, err := newClientForTestServer(srv).SimExperimentReport(context.Background(), 4, &reg)
	require.NoError(t, err)
	assert.Contains(t, lastRequest().Query, "simExperimentReport(id: $id, registeredAt: $registeredAt)")
	assert.Equal(t, map[string]any{"id": 4.0, "registeredAt": reg}, lastRequest().Variables)
	assert.Equal(t, &model.SimExperimentReport{BatchID: 4, Version: 1, Retrospective: true,
		Markdown: "# Strategy lab report\n", JSON: `{"version":1}`}, rep)

	_, err = newClientForTestServer(srv).SimExperimentReport(context.Background(), 4, nil)
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"id": 4.0, "registeredAt": nil}, lastRequest().Variables)
}

func TestGraphQLClient_SimExperimentReportNullIsAnError(t *testing.T) {
	t.Parallel()
	srv, _ := recordingGraphQLServer(t, `{"simExperimentReport": null}`, "")
	_, err := newClientForTestServer(srv).SimExperimentReport(context.Background(), 99, nil)
	assert.EqualError(t, err, "simExperimentReport returned no report (unknown batch id?)")

	errSrv, _ := recordingGraphQLServer(t, "", `registeredAt must be an RFC 3339 time: "x"`)
	_, err = newClientForTestServer(errSrv).SimExperimentReport(context.Background(), 4, nil)
	assert.ErrorContains(t, err, `registeredAt must be an RFC 3339 time: "x"`)
}

func TestWriteSimReport(t *testing.T) {
	t.Parallel()
	rep := &model.SimExperimentReport{Markdown: "# md\n", JSON: `{"v":1}`}
	var out bytes.Buffer
	require.NoError(t, writeSimReport(&out, rep, simReportFormatMarkdown))
	assert.Equal(t, "# md\n", out.String())
	out.Reset()
	require.NoError(t, writeSimReport(&out, rep, simReportFormatJSON))
	assert.Equal(t, "{\"v\":1}\n", out.String())
}

// A bad batch id or format fails before any GraphQL client is built.
func TestSimBatchReportRejectsBadArgumentsBeforeTheAPI(t *testing.T) {
	t.Parallel()
	cmd := cmdSimBatchReport()
	require.NoError(t, cmd.Flags().Set("format", "xml"))
	assert.EqualError(t, cmd.RunE(cmd, []string{"4"}), `--format must be markdown or json, got "xml"`)
	assert.EqualError(t, cmd.RunE(cmd, []string{"0"}), "batch-id must be in [1, 2147483647], got 0")
}
