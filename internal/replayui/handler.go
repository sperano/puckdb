// Package replayui serves the dependency-free rink replay page: one game's
// replayTimeline played back with scrub, play/pause, score, event filters,
// recorded event markers and the shift-derived players on ice.
package replayui

import (
	"embed"
	"io/fs"
	"net/http"

	"github.com/sperano/puckdb/internal/httpx"
)

// The assets are listed one by one so the client's Node tests (web/*_test.js)
// are not served.
//
//go:embed web/index.html web/model.js web/app.js web/style.css
var assets embed.FS

// Handler returns the embedded replay page mounted at prefix (such as
// "/replay"); see httpx.EmbeddedPage for the prefix handling. The page reads
// the game from its ?game= query and its data from GraphQL.
func Handler(prefix string) http.Handler {
	root, err := fs.Sub(assets, "web")
	if err != nil {
		panic(err)
	}
	return httpx.EmbeddedPage(root, prefix)
}
