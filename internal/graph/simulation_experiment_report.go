package graph

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sperano/puckdb/internal/graph/model"
	"github.com/sperano/puckdb/internal/simreport"
)

// ErrInvalidRegisteredAt: simExperimentReport's registeredAt is not an
// RFC 3339 time.
var ErrInvalidRegisteredAt = errors.New("registeredAt must be an RFC 3339 time")

// SimExperimentReporter builds one batch's strategy lab report
// (simreport.PGStore in production).
type SimExperimentReporter interface {
	Report(ctx context.Context, batchID int32, registeredAt *time.Time) (simreport.Report, error)
}

// simExperimentReportImpl reports one batch: null for an id no batch
// has, an error for a malformed registeredAt.
func (r *Resolver) simExperimentReportImpl(ctx context.Context, rawID int, registeredAt *string) (*model.SimExperimentReport, error) {
	if r.SimReports == nil {
		return nil, errDatabaseNotConfigured
	}
	reg, err := parseRegisteredAt(registeredAt)
	if err != nil {
		return nil, err
	}
	id, err := experimentBatchID(rawID)
	if err != nil {
		return nil, nil
	}
	rep, err := r.SimReports.Report(ctx, id, reg)
	if errors.Is(err, simreport.ErrBatchNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("report sim experiment batch %d: %w", id, err)
	}
	return simExperimentReportModel(rep)
}

// parseRegisteredAt reads the optional RFC 3339 registration time.
func parseRegisteredAt(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, strings.TrimSpace(*raw))
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrInvalidRegisteredAt, *raw)
	}
	return &t, nil
}

func simExperimentReportModel(rep simreport.Report) (*model.SimExperimentReport, error) {
	data, err := json.Marshal(rep)
	if err != nil {
		return nil, fmt.Errorf("encode sim experiment report: %w", err)
	}
	var md strings.Builder
	if err := simreport.RenderMarkdown(&md, rep); err != nil {
		return nil, fmt.Errorf("render sim experiment report: %w", err)
	}
	return &model.SimExperimentReport{
		BatchID:       int(rep.Batch.ID),
		Version:       rep.Version,
		Retrospective: rep.Leakage.Retrospective,
		Markdown:      md.String(),
		JSON:          string(data),
	}, nil
}
