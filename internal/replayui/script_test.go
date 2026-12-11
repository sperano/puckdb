package replayui

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

// clientTestScripts are the page's Node test suites: the playback logic
// (model.js), the spoiler-free and recap logic (recap.js), and the page
// against a fake DOM (see web/harness_test.js).
var clientTestScripts = []string{"web/model_test.js", "web/recap_test.js", "web/story_test.js", "web/app_test.js", "web/spoiler_test.js"}

// clientTestTimeout bounds the Node run, so a test stuck on a promise that is
// never resolved fails quickly instead of using up go test's whole budget.
const clientTestTimeout = time.Minute

// TestClientScript runs the page's tests with `node --test`, so `go test
// ./...` covers every page script. Without node the test is skipped locally
// but fails in CI (GitHub Actions sets CI), where the coverage must not vanish.
func TestClientScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("node is required in CI to run %v: %v", clientTestScripts, err)
		}
		t.Skipf("node not installed; %v not run", clientTestScripts)
	}
	ctx, cancel := context.WithTimeout(t.Context(), clientTestTimeout)
	defer cancel()
	args := append([]string{"--test"}, clientTestScripts...)
	output, err := exec.CommandContext(ctx, node, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("node --test %v: %v\n%s", clientTestScripts, err, output)
	}
}
