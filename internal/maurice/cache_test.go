package maurice

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	mcpgo "github.com/mark3labs/mcp-go/mcp"
	"github.com/sperano/puckdb/internal/llm"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func cacheTestTool(name string) llm.Tool {
	return llm.Tool{Type: "function", Function: llm.ToolFunction{Name: name}}
}

// cacheableFlags lists the Cacheable hint of every tool and message of req.
func cacheableFlags(req *llm.Request) (tools, messages []bool) {
	for _, t := range req.Tools {
		tools = append(tools, t.Cacheable)
	}
	for _, m := range req.Messages {
		messages = append(messages, m.Cacheable)
	}
	return tools, messages
}

func TestWithCacheBreakpoints_MarksLastToolSystemAndLastMessage(t *testing.T) {
	req := &llm.Request{
		Messages: []llm.Message{
			{Role: "system", Content: "rules"},
			{Role: "user", Content: "q"},
			{Role: "assistant", ToolCalls: []llm.ToolCall{{ID: "c1"}}},
			{Role: "tool", ToolCallID: "c1", Content: "r"},
		},
		Tools:     []llm.Tool{cacheTestTool("a"), cacheTestTool("b")},
		MaxTokens: 7,
		Effort:    "low",
	}

	marked := withCacheBreakpoints(req)

	tools, messages := cacheableFlags(marked)
	assert.Equal(t, []bool{false, true}, tools)
	assert.Equal(t, []bool{true, false, false, true}, messages)
	assert.Equal(t, 7, marked.MaxTokens)
	assert.Equal(t, "low", marked.Effort)
	tools, messages = cacheableFlags(req)
	assert.Equal(t, []bool{false, false}, tools, "the shared tool snapshot is left untouched")
	assert.Equal(t, []bool{false, false, false, false}, messages, "agentloop's history is left untouched")
}

// Without a leading system message or tools (a forced final answer has no
// tools), only the last message is marked.
func TestWithCacheBreakpoints_WithoutSystemOrTools(t *testing.T) {
	req := &llm.Request{Messages: []llm.Message{
		{Role: "user", Content: "q"},
		{Role: "assistant", Content: "a"},
		{Role: "user", Content: "instruction"},
	}}

	marked := withCacheBreakpoints(req)

	tools, messages := cacheableFlags(marked)
	assert.Nil(t, tools)
	assert.Equal(t, []bool{false, false, true}, messages)
}

// A request holding only the system prompt marks it once, as the system
// breakpoint, and an empty request stays empty.
func TestWithCacheBreakpoints_SystemOnlyAndEmpty(t *testing.T) {
	marked := withCacheBreakpoints(&llm.Request{Messages: []llm.Message{{Role: "system", Content: "rules"}}})
	_, messages := cacheableFlags(marked)
	assert.Equal(t, []bool{true}, messages)

	empty := withCacheBreakpoints(&llm.Request{})
	assert.Nil(t, empty.Messages)
	assert.Nil(t, empty.Tools)
}

// Every request of a turn with tool rounds carries the three breakpoints
// (the title request that may follow is not the turn's).
func TestChat_RequestsCarryCacheBreakpoints(t *testing.T) {
	llmMock := toolTurnLLM()
	mcpMock := newMockMCP()
	mcpMock.listTools = []mcpgo.Tool{mcpgo.NewTool("goals"), mcpgo.NewTool("assists")}
	svc := NewService(llmMock, mcpMock, newTestDB(t), testConfig)
	_, err := svc.Chat(context.Background(), ask("goals and assists?"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())

	llmMock.mu.Lock()
	defer llmMock.mu.Unlock()
	require.GreaterOrEqual(t, len(llmMock.requests), 3, "three turn rounds, then the title request")
	wantMessages := [][]bool{
		{true, true},
		{true, false, false, false, true},
		{true, false, false, false, false, false, true},
	}
	for i, req := range llmMock.requests[:3] {
		tools, messages := cacheableFlags(req)
		assert.Equal(t, []bool{false, true}, tools, "request %d", i)
		assert.Equal(t, "system", req.Messages[0].Role, "request %d", i)
		assert.Equal(t, wantMessages[i], messages, "request %d", i)
	}
}

// anthropicTitleResponse answers the conversation title request, which
// carries no tools and is not recorded.
const anthropicTitleResponse = `{"id":"t1","model":"claude-test","stop_reason":"end_turn","content":[{"type":"text","text":"Goals"}]}`

// anthropicCapture is an Anthropic Messages API stand-in that records each
// turn request body (one with tools) and answers it with the next canned
// response.
type anthropicCapture struct {
	mu        sync.Mutex
	bodies    []map[string]any
	responses []string
}

func (c *anthropicCapture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var decoded map[string]any
	if err := json.Unmarshal(body, &decoded); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if _, ok := decoded["tools"]; !ok {
		_, _ = io.WriteString(w, anthropicTitleResponse)
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	idx := len(c.bodies)
	c.bodies = append(c.bodies, decoded)
	if idx >= len(c.responses) {
		http.Error(w, "unexpected request", http.StatusInternalServerError)
		return
	}
	_, _ = io.WriteString(w, c.responses[idx])
}

// cacheMarked reports whether a decoded wire block carries an ephemeral
// cache_control marker.
func cacheMarked(block any) bool {
	cc, ok := block.(map[string]any)["cache_control"].(map[string]any)
	return ok && cc["type"] == "ephemeral"
}

// markedBlocks lists, for each element of a decoded wire array (tools,
// system blocks, or a message's content blocks), whether it is marked.
func markedBlocks(items any) []bool {
	var out []bool
	for _, item := range items.([]any) {
		out = append(out, cacheMarked(item))
	}
	return out
}

// The translated Anthropic request of each round carries cache_control on
// the last tool, the system prompt and the last content block, and nowhere
// else.
func TestChat_AnthropicRequestCacheControlPlacement(t *testing.T) {
	capture := &anthropicCapture{responses: []string{
		`{"id":"m1","model":"claude-test","stop_reason":"tool_use","content":[{"type":"tool_use","id":"c1","name":"goals","input":{}}]}`,
		`{"id":"m2","model":"claude-test","stop_reason":"end_turn","content":[{"type":"text","text":"done"}]}`,
	}}
	server := httptest.NewServer(capture)
	t.Cleanup(server.Close)
	mcpMock := newMockMCP()
	mcpMock.listTools = []mcpgo.Tool{mcpgo.NewTool("goals"), mcpgo.NewTool("assists")}
	client := llm.NewAnthropicClient(server.URL, "test-key", "claude-test")
	svc := NewService(client, mcpMock, newTestDB(t), testConfig)
	resp, err := svc.Chat(context.Background(), ask("goals?"))
	require.NoError(t, err)
	require.NoError(t, svc.Close())
	assert.Equal(t, "done", resp.Content)

	capture.mu.Lock()
	defer capture.mu.Unlock()
	require.Len(t, capture.bodies, 2)
	for i, body := range capture.bodies {
		assert.Equal(t, []bool{false, true}, markedBlocks(body["tools"]), "request %d tools", i)
		assert.Equal(t, []bool{true}, markedBlocks(body["system"]), "request %d system", i)
	}
	first := capture.bodies[0]["messages"].([]any)
	require.Len(t, first, 1)
	assert.Equal(t, []bool{true}, markedBlocks(first[0].(map[string]any)["content"]))

	second := capture.bodies[1]["messages"].([]any)
	require.Len(t, second, 3, "prompt, tool_use, tool_result")
	assert.Equal(t, []bool{false}, markedBlocks(second[0].(map[string]any)["content"]), "the prompt is no longer the tail")
	assert.Equal(t, []bool{false}, markedBlocks(second[1].(map[string]any)["content"]))
	tail := second[2].(map[string]any)["content"].([]any)
	require.Len(t, tail, 1)
	assert.Equal(t, "tool_result", tail[0].(map[string]any)["type"])
	assert.True(t, cacheMarked(tail[0]), "the tool result closes the cached conversation prefix")
}
