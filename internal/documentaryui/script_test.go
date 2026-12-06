package documentaryui

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

const clientTestTimeout = time.Minute

func TestClientScript(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		if os.Getenv("CI") != "" {
			t.Fatal("node is required in CI")
		}
		t.Skip("node is not installed")
	}
	ctx, cancel := context.WithTimeout(t.Context(), clientTestTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, node, "--test", "web/app_test.js").CombinedOutput()
	if err != nil {
		t.Fatalf("node --test: %v\n%s", err, output)
	}
}
