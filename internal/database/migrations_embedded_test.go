package database

import (
	"io/fs"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// migrationFileName is golang-migrate's file name format: version, name,
// direction.
var migrationFileName = regexp.MustCompile(`^(\d+)_.+\.(up|down)\.sql$`)

// migrationFilesByVersion maps each version of the migrations directory to
// the file names it has per direction.
func migrationFilesByVersion(t *testing.T, fsys fs.FS) map[string]map[string][]string {
	t.Helper()
	entries, err := fs.ReadDir(fsys, migrationsDir)
	require.NoError(t, err)
	byVersion := map[string]map[string][]string{}
	for _, entry := range entries {
		match := migrationFileName.FindStringSubmatch(entry.Name())
		require.NotNil(t, match, "file %q does not follow <version>_<name>.<up|down>.sql", entry.Name())
		version, direction := match[1], match[2]
		if byVersion[version] == nil {
			byVersion[version] = map[string][]string{}
		}
		byVersion[version][direction] = append(byVersion[version][direction], entry.Name())
	}
	return byVersion
}

// Two PRs merged concurrently can each add the same version; the migrator
// then refuses to open the source, so no command can migrate. Every version
// has exactly one up and one down file, and a duplicate names both files.
func TestEmbeddedMigrationsHaveOneFilePerVersionAndDirection(t *testing.T) {
	t.Parallel()
	for version, files := range migrationFilesByVersion(t, migrationsFS) {
		assert.Len(t, files["up"], 1, "version %s up files: %v", version, files["up"])
		assert.Len(t, files["down"], 1, "version %s down files: %v", version, files["down"])
	}
}
