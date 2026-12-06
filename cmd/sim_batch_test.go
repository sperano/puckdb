package cmd

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sperano/puckdb/internal/graph"
	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const shippedBatchExample = "../examples/simbatch-baselines.yaml"

func TestShippedBatchExampleIsValid(t *testing.T) {
	t.Parallel()
	in, err := loadSimBatchInputFromFile(shippedBatchExample)
	require.NoError(t, err)
	require.NoError(t, graph.ValidateCreateSimExperimentBatchInput(*in))
	assert.Len(t, in.Arms, 3)
	assert.Len(t, in.Variants, 2)
}

func TestLoadSimBatchInputFromFile(t *testing.T) {
	t.Parallel()
	_, err := loadSimBatchInputFromFile("")
	assert.EqualError(t, err, "--config is required")

	_, err = loadSimBatchInputFromFile("/nonexistent/batch.yaml")
	assert.ErrorContains(t, err, `read "/nonexistent/batch.yaml"`)

	path := filepath.Join(t.TempDir(), "batch.yaml")
	require.NoError(t, os.WriteFile(path, []byte("name: x\nseedz: [1]\n"), 0o600))
	_, err = loadSimBatchInputFromFile(path)
	assert.ErrorContains(t, err, `decode batch config: error unmarshaling JSON: while decoding JSON: json: unknown field "seedz"`)
}

// An invalid config fails with the validator's fields before any
// GraphQL client is built.
func TestSimBatchCreateRejectsAnInvalidConfigBeforeTheAPI(t *testing.T) {
	t.Parallel()
	data, err := os.ReadFile(shippedBatchExample)
	require.NoError(t, err)
	body := strings.Replace(string(data), "seeds: [1, 2]", "seeds: [1, 1]", 1)
	body = strings.Replace(body, "maxConcurrentRuns: 2", "maxConcurrentRuns: 9", 1)
	path := filepath.Join(t.TempDir(), "batch.yaml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))

	cmd := cmdSimBatchCreate()
	require.NoError(t, cmd.Flags().Set("config", path))
	err = cmd.RunE(cmd, nil)
	var cfgErr *graph.SimExperimentConfigError
	require.ErrorAs(t, err, &cfgErr)
	fields := make([]string, len(cfgErr.Fields))
	for i, f := range cfgErr.Fields {
		fields[i] = f.Field
	}
	assert.Equal(t, []string{"seeds[1]", "budget.maxConcurrentRuns"}, fields)
}

func TestParseBatchID(t *testing.T) {
	t.Parallel()
	id, err := parseBatchID("12")
	require.NoError(t, err)
	assert.Equal(t, 12, id)
	_, err = parseBatchID("x")
	assert.ErrorContains(t, err, `invalid batch-id "x"`)
	_, err = parseBatchID("0")
	assert.EqualError(t, err, "batch-id must be in [1, 2147483647], got 0")
	_, err = parseBatchID("2147483648")
	assert.EqualError(t, err, "batch-id must be in [1, 2147483647], got 2147483648")
	id, err = parseBatchID("2147483647")
	require.NoError(t, err)
	assert.Equal(t, 2147483647, id)
}

const simBatchResponse = `{"simExperimentBatch": {"id": 4, "name": "lab", "status": "budget_exhausted",
	"workflowId": "sim-batch-4", "specVersion": 1, "specHash": "1:abc", "buildVersion": "b7",
	"maxCostUsd": 3, "maxCostUsdPerRun": 1, "maxConcurrentRuns": 2, "maxAttemptsPerRun": 2,
	"spentUsd": 2.5, "error": "", "createdAt": "2026-12-06T10:00:00Z", "startedAt": null, "finishedAt": null,
	"runs": [
		{"id": 10, "runIndex": 0, "season": 20232024, "seed": 1, "draftRotation": 0, "variant": "default",
		 "armOrder": ["a", "b"], "status": "complete", "attempts": 2, "lastError": "", "poolId": 31,
		 "attemptHistory": [
			{"attempt": 1, "poolId": 30, "status": "failed", "error": "boom", "costUsd": 0.5, "buildVersion": "b7", "startedAt": "x", "finishedAt": "y"},
			{"attempt": 2, "poolId": 31, "status": "complete", "error": "", "costUsd": 1, "buildVersion": "b7", "startedAt": "x", "finishedAt": "y"}]},
		{"id": 11, "runIndex": 1, "season": 20232024, "seed": 1, "draftRotation": 1, "variant": "default",
		 "armOrder": ["b", "a"], "status": "skipped_budget", "attempts": 0, "lastError": "", "poolId": null,
		 "attemptHistory": []}]}}`

func TestGraphQLClient_SimExperimentBatch(t *testing.T) {
	t.Parallel()
	srv, lastRequest := recordingGraphQLServer(t, simBatchResponse, "")
	batch, err := newClientForTestServer(srv).SimExperimentBatch(context.Background(), 4)
	require.NoError(t, err)

	assert.Contains(t, lastRequest().Query, "simExperimentBatch(id: $id)")
	assert.Contains(t, lastRequest().Query, "attemptHistory")
	assert.Equal(t, map[string]any{"id": 4.0}, lastRequest().Variables)
	assert.Equal(t, 2.5, batch.SpentUsd)
	require.Len(t, batch.Runs, 2)
	require.NotNil(t, batch.Runs[0].PoolID)
	assert.Equal(t, 31, *batch.Runs[0].PoolID)
	assert.Nil(t, batch.Runs[1].PoolID)

	var out bytes.Buffer
	renderSimBatch(&out, batch)
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	assert.Equal(t, []string{
		`Batch 4 "lab"`,
		"  status:      budget_exhausted",
		"  spent:       $2.5000 of $3.0000 ($1.0000 per run, 2 at once, 2 attempts per run)",
		"  spec:        v1 1:abc (build b7)",
		"",
		"RUN  SEASON    SEED  ROT  VARIANT  STATUS          ATTEMPTS  POOL  COST     ERROR",
		"0    20232024  1     0    default  complete        2         31    $1.5000  ",
		"1    20232024  1     1    default  skipped_budget  0         -     $0.0000  ",
	}, lines)
}

func TestGraphQLClient_SimBatchMutations(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		field string
		call  func(c *GraphQLClient) (*model.SimExperimentBatch, error)
		vars  map[string]any
	}{
		{"cancelSimExperimentBatch", func(c *GraphQLClient) (*model.SimExperimentBatch, error) {
			return c.CancelSimExperimentBatch(context.Background(), 4)
		}, map[string]any{"id": 4.0}},
		{"resumeSimExperimentBatch", func(c *GraphQLClient) (*model.SimExperimentBatch, error) {
			return c.ResumeSimExperimentBatch(context.Background(), 4)
		}, map[string]any{"id": 4.0}},
		{"createSimExperimentBatch", func(c *GraphQLClient) (*model.SimExperimentBatch, error) {
			return c.CreateSimExperimentBatch(context.Background(), &model.CreateSimExperimentBatchInput{Name: "lab"})
		}, nil},
	} {
		t.Run(tc.field, func(t *testing.T) {
			t.Parallel()
			srv, lastRequest := recordingGraphQLServer(t, `{"`+tc.field+`": {"id": 4, "name": "lab", "status": "running"}}`, "")
			batch, err := tc.call(newClientForTestServer(srv))
			require.NoError(t, err)
			assert.Equal(t, 4, batch.ID)
			assert.Equal(t, "running", batch.Status)
			assert.Contains(t, lastRequest().Query, tc.field+"(")
			if tc.vars != nil {
				assert.Equal(t, tc.vars, lastRequest().Variables)
			} else {
				assert.Equal(t, "lab", lastRequest().Variables["input"].(map[string]any)["name"])
			}
		})
	}
}

func TestGraphQLClient_SimBatchNullIsAnError(t *testing.T) {
	t.Parallel()
	srv, _ := recordingGraphQLServer(t, `{"simExperimentBatch": null}`, "")
	_, err := newClientForTestServer(srv).SimExperimentBatch(context.Background(), 99)
	assert.EqualError(t, err, "simExperimentBatch returned no batch (unknown batch id?)")

	errSrv, _ := recordingGraphQLServer(t, "", "sim experiment batch is already running: batch 4")
	_, err = newClientForTestServer(errSrv).ResumeSimExperimentBatch(context.Background(), 4)
	assert.ErrorContains(t, err, "sim experiment batch is already running: batch 4")
}

func TestRenderSimBatchShowsTheError(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	renderSimBatch(&out, &model.SimExperimentBatch{ID: 1, Name: "x", Status: "failed", Error: "load experiment plan: boom"})
	assert.Contains(t, out.String(), "  error:       load experiment plan: boom\n")
	assert.NotContains(t, out.String(), "RUN")
}
