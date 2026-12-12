package replayui

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testPrefix is the mount point the handler tests serve the page under; the
// test server passes the full path, as chi's Mount does.
const testPrefix = "/replay"

func TestHandlerServesPageAndAssets(t *testing.T) {
	server := httptest.NewServer(Handler(testPrefix))
	t.Cleanup(server.Close)

	for _, path := range []string{"/", "/model.js", "/recap.js", "/panels.js", "/story.js", "/app.js", "/style.css"} {
		response, err := http.Get(server.URL + testPrefix + path)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusOK, response.StatusCode, path)
	}
}

func TestHandlerDoesNotServeClientTests(t *testing.T) {
	server := httptest.NewServer(Handler(testPrefix))
	t.Cleanup(server.Close)

	for _, path := range []string{"/model_test.js", "/recap_test.js", "/story_test.js", "/app_test.js", "/spoiler_test.js", "/harness_test.js", "/fixture_test.js"} {
		response, err := http.Get(server.URL + testPrefix + path)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusNotFound, response.StatusCode, path)
	}
}
