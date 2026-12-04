package metrics

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus/testutil"
	dto "github.com/prometheus/client_model/go"
	"github.com/sperano/puckdb/internal/core"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestObserveFSOp(t *testing.T) {
	t.Parallel()

	// Operation names are unique to this test so parallel tests recording
	// real filesystem operations do not change the counts.
	tests := []struct {
		name      string
		operation string
		fileType  core.FileType
		bytes     int
		wantBytes uint64
	}{
		{"read with bytes", "test-read", core.Boxscore, 1024, 1},
		{"write with bytes", "test-write", core.DailySchedule, 2048, 1},
		{"read without bytes", "test-read-empty", core.SeasonStandings, 0, 0},
		{"negative bytes ignored", "test-stat", core.Roster, -1, 0},
		{"unknown type", "test-unknown", core.Unknown, 1, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			label := tt.fileType.String()
			durationsBefore := histogramSampleCount(t, "puckdb_fs_operation_duration_seconds", tt.operation, label)
			bytesBefore := histogramSampleCount(t, "puckdb_fs_bytes", tt.operation, label)

			ObserveFSOp(tt.operation, tt.fileType, time.Millisecond, tt.bytes)

			assert.Equal(t, durationsBefore+1, histogramSampleCount(t, "puckdb_fs_operation_duration_seconds", tt.operation, label))
			assert.Equal(t, bytesBefore+tt.wantBytes, histogramSampleCount(t, "puckdb_fs_bytes", tt.operation, label))
		})
	}
}

// histogramSampleCount returns the number of observations of the worker
// histogram name under the given operation and file_type labels.
func histogramSampleCount(t *testing.T, name, operation, fileType string) uint64 {
	t.Helper()
	families, err := WorkerRegistry.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, m := range family.GetMetric() {
			labels := map[string]string{}
			for _, l := range m.GetLabel() {
				labels[l.GetName()] = l.GetValue()
			}
			if labels["operation"] == operation && labels["file_type"] == fileType {
				return m.GetHistogram().GetSampleCount()
			}
		}
	}
	return 0
}

func TestObserveHTTP(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		api        string
		method     string
		statusCode int
		duration   time.Duration
		bytes      int
	}{
		{"successful GET", "nhl", "GET", 200, 100 * time.Millisecond, 4096},
		{"POST with error", "yahoo", "POST", 500, 2 * time.Second, 256},
		{"GET no bytes", "public", "GET", 204, 50 * time.Millisecond, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				ObserveHTTP(tt.api, tt.method, tt.statusCode, tt.duration, tt.bytes)
			})
		})
	}
}

func TestIncDownload(t *testing.T) {
	t.Parallel()

	tests := []struct {
		fileType core.FileType
		result   string
	}{
		{core.Boxscore, ResultHit},
		{core.DailySchedule, ResultMiss},
		{core.DailyStandings, ResultError},
	}

	for _, tt := range tests {
		t.Run(tt.fileType.String()+"_"+tt.result, func(t *testing.T) {
			assert.NotPanics(t, func() {
				IncDownload(tt.fileType, tt.result)
			})
		})
	}
}

func TestObserveActivityDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		activity string
		duration time.Duration
	}{
		{"DownloadBoxscore", 5 * time.Second},
		{"ProcessSchedule", 100 * time.Millisecond},
		{"SaveToDatabase", 1 * time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.activity, func(t *testing.T) {
			assert.NotPanics(t, func() {
				ObserveActivityDuration(tt.activity, tt.duration)
			})
		})
	}
}

func TestActivityDurationLongSampleUsesFiniteBucket(t *testing.T) {
	t.Parallel()

	const activity = "FetchDayFiniteBucketTest"
	duration := 170 * time.Second
	before := histogramBuckets(t, "puckdb_activity_duration_seconds", "activity", activity)

	ObserveActivityDuration(activity, duration)

	after := histogramBuckets(t, "puckdb_activity_duration_seconds", "activity", activity)
	var found bool
	for upperBound, count := range after {
		if upperBound >= duration.Seconds() && count == before[upperBound]+1 {
			found = true
			break
		}
	}
	assert.True(t, found, "170-second activity must increment a finite bucket")
}

func histogramBuckets(t *testing.T, name, labelName, labelValue string) map[float64]uint64 {
	t.Helper()
	buckets := make(map[float64]uint64)
	families, err := WorkerRegistry.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			if metricLabel(metric.GetLabel(), labelName) != labelValue {
				continue
			}
			for _, bucket := range metric.GetHistogram().GetBucket() {
				buckets[bucket.GetUpperBound()] = bucket.GetCumulativeCount()
			}
		}
	}
	return buckets
}

func metricLabel(labels []*dto.LabelPair, name string) string {
	for _, label := range labels {
		if label.GetName() == name {
			return label.GetValue()
		}
	}
	return ""
}

func TestObserveSimLLMCallDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		provider  string
		model     string
		agentName string
		duration  time.Duration
	}{
		{"anthropic haiku fast", "anthropic", "claude-haiku-4-5", "Sonnet", 250 * time.Millisecond},
		{"anthropic sonnet slow", "anthropic", "claude-sonnet-4-7", "Opus", 8 * time.Second},
		{"local ollama free", "ollama", "llama3.1", "Local", 1500 * time.Millisecond},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				ObserveSimLLMCallDuration(tt.provider, tt.model, tt.agentName, tt.duration)
			})
		})
	}
}

func TestIncSimLLMFailure(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		provider string
		model    string
		reason   string
	}{
		{"timeout", "anthropic", "claude-haiku-4-5", SimFailureTimeout},
		{"api_error", "openai", "gpt-4o", SimFailureAPIError},
		{"tool_use_failure", "anthropic", "claude-sonnet-4-7", SimFailureToolUseFailure},
		{"parse_error", "openai", "gpt-4o-mini", SimFailureParseError},
		{"validation", "anthropic", "claude-haiku-4-5", SimFailureValidation},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				IncSimLLMFailure(tt.provider, tt.model, tt.reason)
			})
		})
	}
}

func TestObserveSimDayDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		duration time.Duration
	}{
		{"fast pool", 5 * time.Second},
		{"slow pool", 90 * time.Second},
		{"big pool", 5 * time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				ObserveSimDayDuration(tt.duration)
			})
		})
	}
}

// SimulationMetricsRegistered pins that all three sim metrics are
// actually registered on the WorkerRegistry — a regression sentinel
// against accidentally dropping them from the init() block.
func TestSimulationMetricsRegistered(t *testing.T) {
	t.Parallel()

	// Trigger one observation per metric so the gatherer sees a
	// concrete instance (HistogramVec / CounterVec only emit family
	// metadata after the first WithLabelValues call).
	ObserveSimLLMCallDuration("anthropic", "claude-haiku-4-5", "RegisteredAgent", 1*time.Second)
	IncSimLLMFailure("anthropic", "claude-haiku-4-5", SimFailureAPIError)
	ObserveSimDayDuration(30 * time.Second)

	families, err := WorkerRegistry.Gather()
	require.NoError(t, err)

	want := map[string]bool{
		"puckdb_sim_llm_call_duration_seconds": false,
		"puckdb_sim_llm_failures_total":        false,
		"puckdb_sim_day_duration_seconds":      false,
	}
	for _, f := range families {
		if _, ok := want[f.GetName()]; ok {
			want[f.GetName()] = true
		}
	}
	for name, found := range want {
		assert.Truef(t, found, "metric %s must be registered on WorkerRegistry", name)
	}
}

func TestHTTPMetricsMiddleware(t *testing.T) {
	t.Parallel()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("ok"))
	})

	middleware := HTTPMetricsMiddleware(handler)

	tests := []struct {
		name   string
		path   string
		method string
	}{
		{"root path", "/", "GET"},
		{"api path", "/api/v1/games", "GET"},
		{"trailing slash normalized", "/metrics/", "GET"},
		{"post request", "/graphql", "POST"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, tt.path, nil)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			assert.Equal(t, http.StatusOK, rr.Code)
			assert.Equal(t, "ok", rr.Body.String())
		})
	}
}

func TestHTTPMetricsMiddleware_StatusCodes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		statusCode int
	}{
		{"200 OK", http.StatusOK},
		{"201 Created", http.StatusCreated},
		{"400 Bad Request", http.StatusBadRequest},
		{"404 Not Found", http.StatusNotFound},
		{"500 Internal Server Error", http.StatusInternalServerError},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.statusCode)
			})

			middleware := HTTPMetricsMiddleware(handler)
			req := httptest.NewRequest("GET", "/test", nil)
			rr := httptest.NewRecorder()

			middleware.ServeHTTP(rr, req)

			assert.Equal(t, tt.statusCode, rr.Code)
		})
	}
}

func TestResponseWriter_WriteHeader(t *testing.T) {
	t.Parallel()

	rr := httptest.NewRecorder()
	rw := &responseWriter{ResponseWriter: rr, statusCode: http.StatusOK}

	rw.WriteHeader(http.StatusNotFound)

	assert.Equal(t, http.StatusNotFound, rw.statusCode)
	assert.Equal(t, http.StatusNotFound, rr.Code)
}

func TestHTTPMetricsMiddleware_LabelsByRoutePattern(t *testing.T) {
	r := chi.NewRouter()
	r.Use(HTTPMetricsMiddleware)
	r.Get("/ping", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r.Get("/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	for _, path := range []string{"/ping", "/users/42", "/no-such-route"} {
		req := httptest.NewRequest("GET", path, nil)
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
	}

	seen := map[string]bool{}
	families, err := APIRegistry.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != "puckdb_http_request_duration_seconds" {
			continue
		}
		for _, m := range family.GetMetric() {
			seen[metricLabel(m.GetLabel(), "api")] = true
		}
	}
	for _, name := range []string{"/ping", "/users/{id}", apiLabelUnmatched} {
		assert.Truef(t, seen[name], "api label %q must be recorded", name)
	}
	for _, name := range []string{"/users/42", "/no-such-route"} {
		assert.Falsef(t, seen[name], "raw request path %q must not be recorded as api label", name)
	}
}

func TestHandlerFor(t *testing.T) {
	t.Parallel()

	t.Run("worker registry", func(t *testing.T) {
		handler := HandlerFor(WorkerRegistry)
		require.NotNil(t, handler)

		req := httptest.NewRequest("GET", "/metrics", nil)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
	})

	t.Run("api registry", func(t *testing.T) {
		handler := HandlerFor(APIRegistry)
		require.NotNil(t, handler)

		req := httptest.NewRequest("GET", "/metrics", nil)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
	})

	t.Run("collector registry", func(t *testing.T) {
		handler := HandlerFor(CollectorRegistry)
		require.NotNil(t, handler)

		req := httptest.NewRequest("GET", "/metrics", nil)
		rr := httptest.NewRecorder()

		handler.ServeHTTP(rr, req)

		assert.Equal(t, http.StatusOK, rr.Code)
	})
}

func TestSetCacheMetrics(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		season   string
		fileType string
		expected int
		found    int
	}{
		{"full cache", "2023", "boxscore", 1000, 1000},
		{"partial cache", "2022", "schedule", 82, 50},
		{"empty cache", "2021", "standings", 100, 0},
		{"zero expected", "2020", "roster", 0, 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				SetCacheMetrics(tt.season, tt.fileType, tt.expected, tt.found)
			})
		})
	}
}

func TestSetCacheMetricsTimestamp(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		SetCacheMetricsTimestamp()
	})
}

func TestSetCacheComputeDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		duration time.Duration
	}{
		{"fast", 100 * time.Millisecond},
		{"medium", 5 * time.Second},
		{"slow", 1 * time.Minute},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				SetCacheComputeDuration(tt.duration)
			})
		})
	}
}

func TestSetCacheDiskSizeBytes(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		bytes int64
	}{
		{"small", 1024},
		{"medium", 1024 * 1024 * 100},
		{"large", 1024 * 1024 * 1024 * 10},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				SetCacheDiskSizeBytes(tt.bytes)
			})
		})
	}
}

func TestSetRedisOAuthTokenValid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		user  string
		valid bool
	}{
		{"valid token", "user1", true},
		{"invalid token", "user2", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.NotPanics(t, func() {
				SetRedisOAuthTokenValid(tt.user, tt.valid)
			})
		})
	}
}

func TestSetRedisMetricsTimestamp(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		SetRedisMetricsTimestamp()
	})
}

func TestSetDBTableRowCount(t *testing.T) {
	t.Parallel()

	tests := []struct {
		table string
		count int64
	}{
		{"players", 5000},
		{"games", 1312},
		{"teams", 32},
	}

	for _, tt := range tests {
		t.Run(tt.table, func(t *testing.T) {
			assert.NotPanics(t, func() {
				SetDBTableRowCount(tt.table, tt.count)
			})
		})
	}
}

func TestSetDBMetricsTimestamp(t *testing.T) {
	t.Parallel()

	assert.NotPanics(t, func() {
		SetDBMetricsTimestamp()
	})
}

// The tests below verify gauge values via prometheus/testutil rather than
// just NotPanics. Different convention from the older tests above —
// stronger guarantee, same in-process cost. Cannot run with t.Parallel()
// since they share global gauge state with each other and with any test
// that writes to the same metric.

func TestTrackActivityDuration(t *testing.T) {
	stop := TrackActivityDuration("UnitTestActivity")
	time.Sleep(1 * time.Millisecond)
	require.NotNil(t, stop)
	assert.NotPanics(t, stop)
	// Calling the returned closure twice must not panic — this is the
	// shape that production code accidentally produces if a deferred
	// stop is also called explicitly.
	assert.NotPanics(t, stop)
}

func TestSetDBSizeBytes(t *testing.T) {
	const want = 1234567890
	SetDBSizeBytes(want)
	assert.Equal(t, float64(want), testutil.ToFloat64(dbSizeBytes))
}

func TestSetDBTableSizeBytes(t *testing.T) {
	const table = "shifts"
	const want = 2_566_955_008
	SetDBTableSizeBytes(table, want)
	assert.Equal(t, float64(want), testutil.ToFloat64(dbTableSizeBytes.WithLabelValues(table)))
}

func TestSetBuildInfo(t *testing.T) {
	// Use a unique version string so this test can't collide with any
	// other test or process-level call to SetBuildInfo.
	const version = "v0.0.0-test-abc123"
	SetBuildInfo(version)
	assert.Equal(t, float64(1), testutil.ToFloat64(buildInfo.WithLabelValues(version)))
}

func TestSetDataPathFileStats(t *testing.T) {
	const fileType = "test-file-type-stats"
	const wantCount = 42
	const wantBytes = 1024 * 1024
	SetDataPathFileStats(fileType, wantCount, wantBytes)
	assert.Equal(t, float64(wantCount), testutil.ToFloat64(dataPathFilesTotal.WithLabelValues(fileType)))
	assert.Equal(t, float64(wantBytes), testutil.ToFloat64(dataPathBytesTotal.WithLabelValues(fileType)))
}

// --- Server lifecycle (StartServer, StartWorkerServer, serveWithShutdown) ---

// reservePort grabs an OS-assigned port on 127.0.0.1, closes the listener,
// and returns the bound address. The test caller then races the metrics
// server to claim that port. There's a tiny TOCTOU window where another
// process could grab the port first, but the loopback-only constraint
// and the immediate handoff make this acceptable for test purposes.
func reservePort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())
	return addr
}

// waitForServer polls until the server responds with 200 on /health or
// the deadline expires. Servers spin up asynchronously, so callers can't
// just hit the endpoint immediately.
func waitForServer(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("server at %s did not become ready", addr)
}

func TestStartServer_GracefulShutdown(t *testing.T) {
	addr := reservePort(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		StartServer(ctx, addr)
		close(done)
	}()

	waitForServer(t, addr)

	// /metrics should respond with 200 — the only purpose of this server
	// is to expose the CollectorRegistry.
	resp, err := http.Get("http://" + addr + "/metrics")
	require.NoError(t, err)
	resp.Body.Close()
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("StartServer did not return after context cancellation")
	}
}

func TestStartWorkerServer_HealthOK(t *testing.T) {
	addr := reservePort(t)
	dataPath := t.TempDir() // exists, so /health should report ok
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- StartWorkerServer(ctx, addr, dataPath, true) }()

	waitForServer(t, addr)

	t.Run("metrics endpoint", func(t *testing.T) {
		resp, err := http.Get("http://" + addr + "/metrics")
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	t.Run("pprof endpoint", func(t *testing.T) {
		resp, err := http.Get("http://" + addr + "/debug/pprof/cmdline")
		require.NoError(t, err)
		resp.Body.Close()
		assert.Equal(t, http.StatusOK, resp.StatusCode)
	})

	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err, "graceful shutdown should return nil")
	case <-time.After(15 * time.Second):
		t.Fatal("StartWorkerServer did not return after context cancellation")
	}
}

func TestStartWorkerServer_HealthFailsForMissingDataPath(t *testing.T) {
	addr := reservePort(t)
	// Path doesn't exist — /health should report 503.
	missingPath := filepath.Join(t.TempDir(), "does-not-exist")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)

	go func() { done <- StartWorkerServer(ctx, addr, missingPath, true) }()

	// Can't use waitForServer because /health would fail — poll /metrics
	// to detect readiness instead.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/metrics")
		if err == nil {
			resp.Body.Close()
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	resp, err := http.Get("http://" + addr + "/health")
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode)

	cancel()
	select {
	case <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("StartWorkerServer did not return after context cancellation")
	}
}

func TestStartWorkerServer_HealthSkipsUnusedDataPath(t *testing.T) {
	addr := reservePort(t)
	missingPath := filepath.Join(t.TempDir(), "does-not-exist")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)

	go func() { done <- StartWorkerServer(ctx, addr, missingPath, false) }()

	waitForServer(t, addr)
	cancel()
	select {
	case err := <-done:
		assert.NoError(t, err)
	case <-time.After(15 * time.Second):
		t.Fatal("StartWorkerServer did not return after context cancellation")
	}
}

func TestServeWithShutdown_ListenError(t *testing.T) {
	// Pre-bind a port so the metrics server's Listen call fails with
	// "address already in use" (or platform equivalent). The function
	// must return that error immediately rather than blocking.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer l.Close()

	srv := &http.Server{Addr: l.Addr().String(), Handler: http.NewServeMux()}
	ctx := t.Context()

	errCh := make(chan error, 1)
	go func() { errCh <- serveWithShutdown(ctx, srv) }()

	select {
	case err := <-errCh:
		require.Error(t, err, "Listen on already-bound port should fail")
	case <-time.After(2 * time.Second):
		t.Fatal("serveWithShutdown should have returned listen error promptly")
	}
}
