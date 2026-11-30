// Package metricsfixtures reads the worker metrics registry for tests that
// assert which labels a code path records. The registry is process-global,
// so callers compare counts before and after the operation under test and
// must not run in parallel with tests that record the same series. Only
// tests import this package.
package metricsfixtures

import (
	"strconv"
	"testing"

	"github.com/sperano/puckdb/internal/core"
	"github.com/sperano/puckdb/internal/metrics"
)

// fsOpDurationMetric is the histogram that records every filesystem
// operation, whether or not it transferred bytes.
const fsOpDurationMetric = "puckdb_fs_operation_duration_seconds"

// FSOpCount returns how many filesystem operations have been recorded under
// the operation and file_type labels.
func FSOpCount(t testing.TB, operation string, ft core.FileType) uint64 {
	t.Helper()
	families, err := metrics.WorkerRegistry.Gather()
	if err != nil {
		t.Fatalf("gather worker metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != fsOpDurationMetric {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := make(map[string]string, len(m.GetLabel()))
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["operation"] == operation && labels["file_type"] == ft.String() {
				return m.GetHistogram().GetSampleCount()
			}
		}
	}
	return 0
}

// downloadTotalMetric is the counter of downloads by file type and result.
const downloadTotalMetric = "puckdb_download_total"

// DownloadCount returns how many downloads have been recorded under the
// file_type and result labels.
func DownloadCount(t testing.TB, ft core.FileType, result string) float64 {
	t.Helper()
	families, err := metrics.WorkerRegistry.Gather()
	if err != nil {
		t.Fatalf("gather worker metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != downloadTotalMetric {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := make(map[string]string, len(m.GetLabel()))
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["file_type"] == ft.String() && labels["result"] == result {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}

// throttleRetriesMetric is the counter of Yahoo downloads retried after a
// throttle, by status code.
const throttleRetriesMetric = "puckdb_yahoo_throttle_retries_total"

// ThrottleRetryCount returns how many throttle retries have been recorded
// under the status_code label of statusCode.
func ThrottleRetryCount(t testing.TB, statusCode int) float64 {
	t.Helper()
	families, err := metrics.WorkerRegistry.Gather()
	if err != nil {
		t.Fatalf("gather worker metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != throttleRetriesMetric {
			continue
		}
		for _, m := range family.GetMetric() {
			for _, l := range m.GetLabel() {
				if l.GetName() == "status_code" && l.GetValue() == strconv.Itoa(statusCode) {
					return m.GetCounter().GetValue()
				}
			}
		}
	}
	return 0
}

// simLLMFailuresMetric is the counter of simulation LLM failures by
// provider, model and reason.
const simLLMFailuresMetric = "puckdb_sim_llm_failures_total"

// SimLLMFailureCount returns how many simulation LLM failures have been
// recorded under the provider, model and reason labels.
func SimLLMFailureCount(t testing.TB, provider, model, reason string) float64 {
	t.Helper()
	families, err := metrics.WorkerRegistry.Gather()
	if err != nil {
		t.Fatalf("gather worker metrics: %v", err)
	}
	for _, family := range families {
		if family.GetName() != simLLMFailuresMetric {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := make(map[string]string, len(m.GetLabel()))
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["provider"] == provider && labels["model"] == model && labels["reason"] == reason {
				return m.GetCounter().GetValue()
			}
		}
	}
	return 0
}
