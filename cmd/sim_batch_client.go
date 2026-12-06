package cmd

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/sperano/puckdb/internal/graph/model"
)

// simBatchFields selects what `puckdb sim batch` prints.
const simBatchFields = `id name status workflowId specVersion specHash buildVersion
	maxCostUsd maxCostUsdPerRun maxConcurrentRuns maxAttemptsPerRun spentUsd error
	createdAt startedAt finishedAt`

// simBatchRunFields selects every run of a batch for `sim batch status`.
const simBatchRunFields = `runs { id runIndex season seed draftRotation variant armOrder status
	attempts lastError poolId attemptHistory { attempt poolId status error costUsd buildVersion startedAt finishedAt } }`

// CreateSimExperimentBatch calls createSimExperimentBatch.
func (c *GraphQLClient) CreateSimExperimentBatch(ctx context.Context, input *model.CreateSimExperimentBatchInput) (*model.SimExperimentBatch, error) {
	return c.simBatchCall(ctx, `mutation($input: CreateSimExperimentBatchInput!) {
		createSimExperimentBatch(input: $input) { `+simBatchFields+` } }`,
		"createSimExperimentBatch", map[string]any{"input": input})
}

// SimExperimentBatch reads one batch with its runs.
func (c *GraphQLClient) SimExperimentBatch(ctx context.Context, id int) (*model.SimExperimentBatch, error) {
	return c.simBatchCall(ctx, `query($id: Int!) {
		simExperimentBatch(id: $id) { `+simBatchFields+` `+simBatchRunFields+` } }`,
		"simExperimentBatch", map[string]any{"id": id})
}

// CancelSimExperimentBatch calls cancelSimExperimentBatch.
func (c *GraphQLClient) CancelSimExperimentBatch(ctx context.Context, id int) (*model.SimExperimentBatch, error) {
	return c.simBatchCall(ctx, `mutation($id: Int!) {
		cancelSimExperimentBatch(id: $id) { `+simBatchFields+` } }`,
		"cancelSimExperimentBatch", map[string]any{"id": id})
}

// ResumeSimExperimentBatch calls resumeSimExperimentBatch.
func (c *GraphQLClient) ResumeSimExperimentBatch(ctx context.Context, id int) (*model.SimExperimentBatch, error) {
	return c.simBatchCall(ctx, `mutation($id: Int!) {
		resumeSimExperimentBatch(id: $id) { `+simBatchFields+` } }`,
		"resumeSimExperimentBatch", map[string]any{"id": id})
}

// simBatchCall runs a batch query or mutation and decodes its batch; a
// null batch (an unknown id) is an error.
func (c *GraphQLClient) simBatchCall(ctx context.Context, doc, field string, variables map[string]any) (*model.SimExperimentBatch, error) {
	resp, err := c.execute(ctx, doc, variables)
	if err != nil {
		return nil, err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(resp.Data, &raw); err != nil {
		return nil, fmt.Errorf("parse %s response: %w", field, err)
	}
	payload, ok := raw[field]
	if !ok || string(payload) == "null" {
		return nil, fmt.Errorf("%s returned no batch (unknown batch id?)", field)
	}
	var batch model.SimExperimentBatch
	if err := json.Unmarshal(payload, &batch); err != nil {
		return nil, fmt.Errorf("parse %s batch: %w", field, err)
	}
	return &batch, nil
}
