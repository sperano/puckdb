package documentaryui

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/sperano/puckdb/internal/appuser"
	"github.com/sperano/puckdb/internal/documentaryview"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const documentaryUser = "018f7d44-5b1d-7e2f-8b5c-f74bc12fb177"

const firstOverflowLeagueID = int64(math.MaxInt32) + 1

type fakeReader struct {
	leagues []documentaryview.League
	story   documentaryview.Story
	err     error
	calls   []string
}

func (f *fakeReader) Leagues(_ context.Context, user string) ([]documentaryview.League, error) {
	f.calls = append(f.calls, "leagues "+user)
	return f.leagues, f.err
}

func (f *fakeReader) Story(_ context.Context, user string, league int32) (documentaryview.Story, error) {
	f.calls = append(f.calls, fmt.Sprintf("story %s %d", user, league))
	return f.story, f.err
}

func authenticatedRequest(path string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, path, nil)
	return request.WithContext(appuser.WithUser(request.Context(), appuser.User{ID: documentaryUser}))
}

func TestAPIRequiresIdentityAndValidLeague(t *testing.T) {
	reader := &fakeReader{}

	response := httptest.NewRecorder()
	LeaguesHandler(reader).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/leagues", nil))
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Empty(t, reader.calls)

	response = httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/story?league=7", nil))
	assert.Equal(t, http.StatusUnauthorized, response.Code)
	assert.Empty(t, reader.calls)

	response = httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, authenticatedRequest("/api/story?league=oops"))
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Empty(t, reader.calls)

	maxLeagueID := strconv.FormatInt(math.MaxInt32, 10)
	response = httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, authenticatedRequest("/api/story?league="+maxLeagueID))
	assert.Equal(t, http.StatusOK, response.Code)
	assert.Equal(t, []string{"story " + documentaryUser + " " + maxLeagueID}, reader.calls)

	reader.calls = nil
	response = httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, authenticatedRequest("/api/story?league="+strconv.FormatInt(firstOverflowLeagueID, 10)))
	assert.Equal(t, http.StatusBadRequest, response.Code)
	assert.Empty(t, reader.calls)
}

func TestStoryAPIRefusesUnlinkedLeague(t *testing.T) {
	reader := &fakeReader{err: documentaryview.ErrLeagueNotLinked}
	response := httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, authenticatedRequest("/api/story?league=7"))

	assert.Equal(t, http.StatusForbidden, response.Code)
}

func TestStoryAPIReturnsAuthorizedStory(t *testing.T) {
	reader := &fakeReader{story: documentaryview.Story{League: documentaryview.League{ID: 7, Name: "Pool"}}}
	response := httptest.NewRecorder()
	StoryHandler(reader).ServeHTTP(response, authenticatedRequest("/api/story?league=7"))

	require.Equal(t, http.StatusOK, response.Code)
	var story documentaryview.Story
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &story))
	assert.Equal(t, int32(7), story.League.ID)
	assert.Equal(t, []string{"story " + documentaryUser + " 7"}, reader.calls)
}

func TestHandlerServesPageAndOnlyEmbeddedAssets(t *testing.T) {
	server := httptest.NewServer(Handler("/documentary"))
	t.Cleanup(server.Close)
	for _, path := range []string{"/", "/app.js", "/style.css"} {
		response, err := http.Get(server.URL + "/documentary" + path)
		require.NoError(t, err)
		assert.NoError(t, response.Body.Close())
		assert.Equal(t, http.StatusOK, response.StatusCode, path)
	}
	response, err := http.Get(server.URL + "/documentary/app_test.js")
	require.NoError(t, err)
	assert.NoError(t, response.Body.Close())
	assert.Equal(t, http.StatusNotFound, response.StatusCode)
}
