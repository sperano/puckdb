package usagechange

import (
	"go/build"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const modulePath = "github.com/sperano/puckdb"

// leaguePackages are the packages that know a fantasy league (its rules,
// rosters, rankings or users). Usage change detection stays league-independent,
// so this package must reach none of them, even indirectly.
var leaguePackages = []string{
	"internal/draft", "internal/draftboard", "internal/draftrank", "internal/draftrecommend",
	"internal/draftsession", "internal/draftwatch", "internal/yahooaccess", "internal/yahookey",
	"internal/yahoolink", "internal/newsadjust", "internal/projection", "internal/maurice",
	"internal/mcpserver", "internal/appuser", "internal/graph", "internal/worker",
}

func TestPackageImportsNoLeagueCode(t *testing.T) {
	deps := moduleDeps(t, ".", map[string]bool{})
	require.Contains(t, deps, modulePath+"/internal/usagefeature", "the walk must see the package's own imports")
	for _, pkg := range leaguePackages {
		for dep := range deps {
			assert.False(t, dep == modulePath+"/"+pkg || strings.HasPrefix(dep, modulePath+"/"+pkg+"/"),
				"usagechange reaches %s", dep)
		}
	}
}

// moduleDeps returns the module packages dir imports, transitively,
// excluding test files.
func moduleDeps(t *testing.T, dir string, seen map[string]bool) map[string]bool {
	t.Helper()
	pkg, err := build.ImportDir(dir, 0)
	require.NoError(t, err)
	for _, imp := range pkg.Imports {
		if !strings.HasPrefix(imp, modulePath+"/") || seen[imp] {
			continue
		}
		seen[imp] = true
		rel := strings.TrimPrefix(imp, modulePath+"/")
		moduleDeps(t, filepath.Join("..", "..", filepath.FromSlash(rel)), seen)
	}
	return seen
}
