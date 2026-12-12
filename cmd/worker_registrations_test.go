package cmd

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/sperano/puckdb/internal/temporal"
	"github.com/sperano/puckdb/internal/worker/shared"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
)

// workerSourceRoot holds every package with workflow code, relative to cmd/.
const workerSourceRoot = "../internal/worker"

// workflowSDKImport marks a file as workflow code for the scheduled-name scan.
const workflowSDKImport = `"go.temporal.io/sdk/workflow"`

// recordingWorker records the activity names registration helpers register.
// Every other worker.Worker method panics (the embedded nil interface).
type recordingWorker struct {
	worker.Worker
	activities []string
}

func (w *recordingWorker) RegisterActivity(a any) {
	w.activities = append(w.activities, temporalActivityName(a))
}

func (w *recordingWorker) RegisterActivityWithOptions(a any, options activity.RegisterOptions) {
	name := options.Name
	if name == "" {
		name = temporalActivityName(a)
	}
	w.activities = append(w.activities, name)
}

// temporalActivityName derives an activity's default name the way the
// Temporal SDK does: the function's last dotted element without the "-fm"
// suffix of a method value.
func temporalActivityName(a any) string {
	full := runtime.FuncForPC(reflect.ValueOf(a).Pointer()).Name()
	return strings.TrimSuffix(full[strings.LastIndex(full, ".")+1:], "-fm")
}

// registeredWorkerActivities returns, per task queue, every activity name the
// tasks, asset and sim workers register (the admin queue registers its own inline).
func registeredWorkerActivities() map[string][]string {
	tasks := &recordingWorker{}
	registerTaskQueueActivities(tasks, taskActivityDeps{})
	assets := &recordingWorker{}
	registerAssetQueueActivities(assets, nil, nil)
	sim := &recordingWorker{}
	registerSimQueueActivities(sim, nil, nil)
	return map[string][]string{
		temporal.QueueTasks:    tasks.activities,
		shared.TaskQueueAssets: assets.activities,
		shared.TaskQueueSim:    sim.activities,
	}
}

// scheduledActivityNames collects, from every workflow-code file under
// workerSourceRoot, the names a workflow can schedule: method values passed
// as functions (a selector not in call position) and string literals (named
// activities). A superset of what is scheduled, never a subset.
func scheduledActivityNames(t *testing.T) map[string]bool {
	t.Helper()
	names := make(map[string]bool)
	fset := token.NewFileSet()
	err := filepath.WalkDir(workerSourceRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		if !importsPath(file, workflowSDKImport) {
			return nil
		}
		collectReferencedNames(file, names)
		return nil
	})
	require.NoError(t, err)
	return names
}

func importsPath(file *ast.File, path string) bool {
	for _, spec := range file.Imports {
		if spec.Path.Value == path {
			return true
		}
	}
	return false
}

// collectReferencedNames adds every non-call selector name and string literal
// in file. It does not check that a name reaches workflow.ExecuteActivity, so
// it only proves a registration is not stale: an unrelated field, method value
// or string sharing a dead activity's name in a workflow file keeps that
// activity passing the test.
func collectReferencedNames(file *ast.File, names map[string]bool) {
	called := make(map[*ast.SelectorExpr]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.CallExpr:
			if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
				called[sel] = true
			}
		case *ast.SelectorExpr:
			if !called[n] {
				names[n.Sel.Name] = true
			}
		case *ast.BasicLit:
			if n.Kind == token.STRING {
				if s, err := strconv.Unquote(n.Value); err == nil {
					names[s] = true
				}
			}
		}
		return true
	})
}

// TestRegisteredActivitiesAreScheduled keeps registrations tied to what a
// workflow can run: every registered activity is scheduled by workflow code,
// and one that only runs in-process inside another one (ImportDayIfChanged's
// per-file imports) is not registered.
func TestRegisteredActivitiesAreScheduled(t *testing.T) {
	scheduled := scheduledActivityNames(t)
	for queue, registered := range registeredWorkerActivities() {
		require.NotEmpty(t, registered, queue)
		onQueue := make(map[string]bool, len(registered))
		for _, name := range registered {
			assert.False(t, onQueue[name], "%s registered twice on %s", name, queue)
			onQueue[name] = true
			assert.True(t, scheduled[name],
				"%s is registered on %s but no workflow schedules it: unregister it", name, queue)
		}
	}
}

// TestPlayerFeatureRefreshRunsOnTheTasksQueue: the NHL season and player log
// imports schedule RefreshPlayerFeatures, RefreshUsageAlerts and (the NHL
// season import) RefreshCuriosityStreaks on their own queue, puckdb-tasks,
// so only the tasks worker may register them.
func TestPlayerFeatureRefreshRunsOnTheTasksQueue(t *testing.T) {
	for _, refresh := range []string{"RefreshPlayerFeatures", "RefreshUsageAlerts", "RefreshCuriosityStreaks"} {
		for queue, registered := range registeredWorkerActivities() {
			assert.Equal(t, queue == temporal.QueueTasks, slices.Contains(registered, refresh), "%s on %s", refresh, queue)
		}
	}
}
