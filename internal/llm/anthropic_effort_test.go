package llm

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// sentAnthropicBody sends req through the Anthropic client to a test server
// and returns the request body it received, decoded as a generic map.
func sentAnthropicBody(t *testing.T, req *Request) map[string]any {
	t.Helper()
	var body map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.NoError(t, json.Unmarshal(raw, &body))
		_ = json.NewEncoder(w).Encode(anthropicResponse{StopReason: "end_turn",
			Content: []anthropicContent{{Type: "text", Text: "ok"}}})
	}))
	defer server.Close()
	_, err := NewAnthropicClient(server.URL, "test-key", "claude-test").Complete(context.Background(), req)
	require.NoError(t, err)
	return body
}

func TestAnthropicComplete_EffortSendsAdaptiveThinking(t *testing.T) {
	t.Parallel()
	body := sentAnthropicBody(t, &Request{Messages: []Message{{Role: "user", Content: "Hello"}}, Effort: EffortMedium})
	assert.Equal(t, map[string]any{"type": "adaptive"}, body["thinking"])
	assert.Equal(t, map[string]any{"effort": "medium"}, body["output_config"])
}

func TestAnthropicComplete_NoEffortSendsNoThinkingSetting(t *testing.T) {
	t.Parallel()
	body := sentAnthropicBody(t, &Request{Messages: []Message{{Role: "user", Content: "Hello"}}})
	assert.NotContains(t, body, "thinking")
	assert.NotContains(t, body, "output_config")
}

func TestOpenAIClient_IgnoresEffort(t *testing.T) {
	t.Parallel()
	var raw []byte
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var err error
		raw, err = io.ReadAll(r.Body)
		assert.NoError(t, err)
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`))
	}))
	defer server.Close()
	_, err := NewOpenAIClient(server.URL, "", "test-model").Complete(context.Background(),
		&Request{Messages: []Message{{Role: "user", Content: "Hello"}}, Effort: EffortHigh})
	require.NoError(t, err)
	var body map[string]any
	require.NoError(t, json.Unmarshal(raw, &body))
	for _, key := range []string{"thinking", "output_config", "reasoning_effort", "effort"} {
		assert.NotContains(t, body, key)
	}
}
