package simulation

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordedDispatch records the calls a turn MCP server dispatched and
// answers each with results[name].
type recordedDispatch struct {
	mu      sync.Mutex
	calls   []string
	results map[string]string
}

func (d *recordedDispatch) dispatch(_ context.Context, name, arguments string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, name+" "+arguments)
	return d.results[name]
}

func (d *recordedDispatch) recorded() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.calls...)
}

var turnMCPTestTools = []llm.Tool{
	{Type: "function", Function: llm.ToolFunction{
		Name: "draft_player", Description: "Draft one player.",
		Parameters: json.RawMessage(`{"type":"object","properties":{"player_id":{"type":"integer"}},"required":["player_id"]}`),
	}},
	{Type: "function", Function: llm.ToolFunction{Name: "update_notes", Description: "Notes."}},
}

func startTestTurnMCPServer(t *testing.T) (*turnMCPServer, *recordedDispatch) {
	t.Helper()
	d := &recordedDispatch{results: map[string]string{
		"draft_player": "ok: player drafted",
		"update_notes": "error: notes too long",
	}}
	srv, err := startTurnMCPServer(context.Background(), turnMCPTestTools, d.dispatch)
	require.NoError(t, err)
	return srv, d
}

// connectTurnMCP is a real MCP client of srv, authenticated with token.
func connectTurnMCP(t *testing.T, srv *turnMCPServer, token string) *client.Client {
	t.Helper()
	c, err := client.NewStreamableHttpClient(srv.url,
		transport.WithHTTPHeaders(map[string]string{"Authorization": "Bearer " + token}))
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Close() })
	ctx := context.Background()
	require.NoError(t, c.Start(ctx))
	_, err = c.Initialize(ctx, mcp.InitializeRequest{Params: mcp.InitializeParams{
		ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION,
		ClientInfo:      mcp.Implementation{Name: "test", Version: "1"},
	}})
	require.NoError(t, err)
	return c
}

func TestTurnMCPServerRefusesAWrongOrMissingToken(t *testing.T) {
	t.Parallel()
	srv, d := startTestTurnMCPServer(t)
	defer srv.close()
	body := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"draft_player","arguments":{"player_id":1}}}`
	for name, header := range map[string]string{
		"missing":   "",
		"wrong":     "Bearer " + strings.Repeat("0", len(srv.token)),
		"no scheme": srv.token,
	} {
		req, err := http.NewRequest(http.MethodPost, srv.url, strings.NewReader(body))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		resp, err := http.DefaultClient.Do(req)
		require.NoError(t, err)
		_ = resp.Body.Close()
		assert.Equal(t, http.StatusUnauthorized, resp.StatusCode, name)
		assert.Equal(t, "Bearer", resp.Header.Get("WWW-Authenticate"), name)
	}
	assert.Empty(t, d.recorded(), "no refused request reaches dispatch")
}

func TestTurnMCPServerListsExactlyTheTurnsTools(t *testing.T) {
	t.Parallel()
	srv, _ := startTestTurnMCPServer(t)
	defer srv.close()
	c := connectTurnMCP(t, srv, srv.token)

	res, err := c.ListTools(context.Background(), mcp.ListToolsRequest{})
	require.NoError(t, err)
	require.Len(t, res.Tools, 2)
	// The client decodes the schema into its own type, so compare the
	// re-encoded JSON by value, not by bytes.
	want := map[string]string{
		"draft_player": `{"type":"object","properties":{"player_id":{"type":"integer"}},"required":["player_id"]}`,
		"update_notes": `{"type":"object","properties":{},"required":[]}`,
	}
	descriptions := map[string]string{}
	for _, tool := range res.Tools {
		schema, err := json.Marshal(tool.InputSchema)
		require.NoError(t, err)
		require.Contains(t, want, tool.Name)
		assert.JSONEq(t, want[tool.Name], string(schema), tool.Name)
		descriptions[tool.Name] = tool.Description
	}
	assert.Equal(t, map[string]string{"draft_player": "Draft one player.", "update_notes": "Notes."}, descriptions)
}

func TestTurnMCPServerDispatchesCalls(t *testing.T) {
	t.Parallel()
	srv, d := startTestTurnMCPServer(t)
	defer srv.close()
	c := connectTurnMCP(t, srv, srv.token)
	ctx := context.Background()

	ok, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name: "draft_player", Arguments: map[string]any{"player_id": 8478402},
	}})
	require.NoError(t, err)
	assert.False(t, ok.IsError)
	require.Len(t, ok.Content, 1)
	assert.Equal(t, "ok: player drafted", ok.Content[0].(mcp.TextContent).Text)

	refused, err := c.CallTool(ctx, mcp.CallToolRequest{Params: mcp.CallToolParams{Name: "update_notes"}})
	require.NoError(t, err)
	assert.True(t, refused.IsError, "an error: result is a tool error")
	assert.Equal(t, "error: notes too long", refused.Content[0].(mcp.TextContent).Text)

	assert.Equal(t, []string{`draft_player {"player_id":8478402}`, "update_notes {}"}, d.recorded())
}

func TestTurnMCPServerStopsAfterClose(t *testing.T) {
	t.Parallel()
	srv, d := startTestTurnMCPServer(t)
	c := connectTurnMCP(t, srv, srv.token)
	srv.close()

	_, err := c.CallTool(context.Background(), mcp.CallToolRequest{Params: mcp.CallToolParams{
		Name: "draft_player", Arguments: map[string]any{"player_id": 1},
	}})
	require.Error(t, err)
	_, err = http.Post(srv.url, "application/json", strings.NewReader("{}"))
	require.Error(t, err, "the listener is closed")
	assert.Empty(t, d.recorded())
}

func TestTurnMCPServerRefusesACallInFlightAtClose(t *testing.T) {
	t.Parallel()
	srv, d := startTestTurnMCPServer(t)
	srv.mu.Lock()
	srv.closed = true
	srv.mu.Unlock()
	res, err := srv.handle("draft_player")(context.Background(), mcp.CallToolRequest{})
	require.NoError(t, err)
	assert.True(t, res.IsError)
	assert.Equal(t, "error: the turn is over", res.Content[0].(mcp.TextContent).Text)
	assert.Empty(t, d.recorded())
	srv.close()
}

func TestTurnMCPServerConfig(t *testing.T) {
	t.Parallel()
	srv, _ := startTestTurnMCPServer(t)
	defer srv.close()
	raw, err := srv.mcpConfig()
	require.NoError(t, err)
	var cfg map[string]map[string]struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	require.NoError(t, json.Unmarshal(raw, &cfg))
	sim := cfg["mcpServers"]["sim"]
	assert.Equal(t, "http", sim.Type)
	assert.Equal(t, srv.url, sim.URL)
	assert.True(t, strings.HasPrefix(sim.URL, "http://127.0.0.1:") && strings.HasSuffix(sim.URL, "/mcp"), sim.URL)
	assert.Equal(t, map[string]string{"Authorization": "Bearer " + srv.token}, sim.Headers)
	assert.Len(t, srv.token, 2*turnMCPTokenBytes)
}
