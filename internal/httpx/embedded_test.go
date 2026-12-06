package httpx

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// embeddedPrefix is the mount point the EmbeddedPage tests serve under; the
// test server passes the full path, as chi's Mount does.
const embeddedPrefix = "/page"

func newEmbeddedPageServer(t *testing.T) *httptest.Server {
	t.Helper()
	root := fstest.MapFS{
		"index.html": {Data: []byte("<p>index</p>")},
		"app.js":     {Data: []byte("app")},
	}
	server := httptest.NewServer(EmbeddedPage(root, embeddedPrefix))
	t.Cleanup(server.Close)
	return server
}

func TestEmbeddedPageServesFilesUnderPrefix(t *testing.T) {
	server := newEmbeddedPageServer(t)
	for path, body := range map[string]string{"/": "<p>index</p>", "/app.js": "app"} {
		response, err := http.Get(server.URL + embeddedPrefix + path)
		require.NoError(t, err)
		got, err := io.ReadAll(response.Body)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusOK, response.StatusCode, path)
		assert.Equal(t, body, string(got), path)
	}
}

func TestEmbeddedPageRedirectsBarePrefixKeepingQuery(t *testing.T) {
	server := newEmbeddedPageServer(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for path, location := range map[string]string{
		embeddedPrefix:             embeddedPrefix + "/",
		embeddedPrefix + "?game=7": embeddedPrefix + "/?game=7",
	} {
		response, err := client.Get(server.URL + path)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusMovedPermanently, response.StatusCode, path)
		assert.Equal(t, location, response.Header.Get("Location"), path)
	}
}

func TestEmbeddedPageDoesNotServeOutsidePrefix(t *testing.T) {
	server := newEmbeddedPageServer(t)
	for _, path := range []string{"/", "/app.js", "/pages/app.js", embeddedPrefix + "/missing.js"} {
		response, err := http.Get(server.URL + path)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusNotFound, response.StatusCode, path)
	}
}
