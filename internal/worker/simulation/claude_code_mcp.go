package simulation

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/sperano/puckdb/internal/llm"
)

// turnMCPServerName / turnMCPServerVersion identify the per-turn MCP
// server to the CLI.
const (
	turnMCPServerName    = "puckdb-sim"
	turnMCPServerVersion = "1"
)

// turnMCPEndpointPath is the server's one HTTP endpoint.
const turnMCPEndpointPath = "/mcp"

// turnMCPTokenBytes is the size of a turn's random bearer token.
const turnMCPTokenBytes = 32

// turnMCPReadHeaderTimeout bounds a request's headers.
const turnMCPReadHeaderTimeout = 10 * time.Second

// turnMCPShutdownTimeout bounds waiting for in-flight requests on close.
const turnMCPShutdownTimeout = 5 * time.Second

// turnMCPEmptyArguments stands for a call without arguments.
const turnMCPEmptyArguments = "{}"

// toolErrorPrefix starts every refused tool result the executors write.
const toolErrorPrefix = "error:"

// errTurnMCPClosed answers a call arriving after the turn ended.
var errTurnMCPClosed = errors.New("the turn is over")

// turnMCPDispatch runs one tool call; it is called with the server's
// lock held, so calls never run concurrently.
type turnMCPDispatch func(ctx context.Context, name, arguments string) string

// turnMCPServer is one claude-code turn's MCP server: on loopback, a
// random port, every request authenticated by the turn's random bearer
// token, exposing only the phase's tools, whose calls run one at a time
// through dispatch.
type turnMCPServer struct {
	http  *http.Server
	url   string
	token string

	mu       sync.Mutex
	closed   bool
	dispatch turnMCPDispatch
	served   chan struct{}
}

// startTurnMCPServer starts the server for tools. ctx bounds every tool
// call it runs.
func startTurnMCPServer(ctx context.Context, tools []llm.Tool, dispatch turnMCPDispatch) (*turnMCPServer, error) {
	token, err := newTurnMCPToken()
	if err != nil {
		return nil, err
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("simulation: turn mcp listen: %w", err)
	}
	s := &turnMCPServer{
		url:      "http://" + ln.Addr().String() + turnMCPEndpointPath,
		token:    token,
		dispatch: dispatch,
		served:   make(chan struct{}),
	}
	mcpSrv := server.NewMCPServer(turnMCPServerName, turnMCPServerVersion, server.WithToolCapabilities(false))
	for _, tool := range tools {
		mcpSrv.AddTool(turnMCPTool(tool), s.handle(tool.Function.Name))
	}
	mux := http.NewServeMux()
	mux.Handle(turnMCPEndpointPath, s.requireToken(server.NewStreamableHTTPServer(mcpSrv, server.WithStateLess(true))))
	s.http = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: turnMCPReadHeaderTimeout,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		defer close(s.served)
		_ = s.http.Serve(ln)
	}()
	return s, nil
}

// newTurnMCPToken returns a random hex token.
func newTurnMCPToken() (string, error) {
	b := make([]byte, turnMCPTokenBytes)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("simulation: turn mcp token: %w", err)
	}
	return hex.EncodeToString(b), nil
}

// turnMCPTool converts an llm.Tool to its MCP definition.
func turnMCPTool(t llm.Tool) mcp.Tool {
	schema := t.Function.Parameters
	if len(schema) == 0 {
		schema = json.RawMessage(`{"type":"object"}`)
	}
	return mcp.NewToolWithRawSchema(t.Function.Name, t.Function.Description, schema)
}

// requireToken refuses, with 401, every request whose Authorization
// header is not "Bearer <token>".
func (s *turnMCPServer) requireToken(next http.Handler) http.Handler {
	want := []byte("Bearer " + s.token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := []byte(r.Header.Get("Authorization"))
		if subtle.ConstantTimeCompare(got, want) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handle answers one tool's calls through dispatch, one at a time; a
// result starting with toolErrorPrefix is marked as a tool error.
func (s *turnMCPServer) handle(name string) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		args, err := turnMCPArguments(req)
		if err != nil {
			return mcp.NewToolResultError(fmt.Sprintf("%s %v", toolErrorPrefix, err)), nil
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed {
			return mcp.NewToolResultError(fmt.Sprintf("%s %v", toolErrorPrefix, errTurnMCPClosed)), nil
		}
		result := s.dispatch(ctx, name, args)
		if strings.HasPrefix(result, toolErrorPrefix) {
			return mcp.NewToolResultError(result), nil
		}
		return mcp.NewToolResultText(result), nil
	}
}

// turnMCPArguments returns a call's arguments as JSON text.
func turnMCPArguments(req mcp.CallToolRequest) (string, error) {
	switch raw := req.GetRawArguments().(type) {
	case nil:
		return turnMCPEmptyArguments, nil
	case json.RawMessage:
		return string(raw), nil
	default:
		b, err := json.Marshal(raw)
		if err != nil {
			return "", fmt.Errorf("arguments: %w", err)
		}
		return string(b), nil
	}
}

// mcpConfig is the --mcp-config JSON naming this server.
func (s *turnMCPServer) mcpConfig() ([]byte, error) {
	type httpServer struct {
		Type    string            `json:"type"`
		URL     string            `json:"url"`
		Headers map[string]string `json:"headers"`
	}
	return json.Marshal(map[string]map[string]httpServer{
		"mcpServers": {claudeCodeMCPServerName: {
			Type:    "http",
			URL:     s.url,
			Headers: map[string]string{"Authorization": "Bearer " + s.token},
		}},
	})
}

// close refuses every later call, then stops the server. Once it
// returns, dispatch is never called again.
func (s *turnMCPServer) close() {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), turnMCPShutdownTimeout)
	defer cancel()
	if err := s.http.Shutdown(ctx); err != nil {
		_ = s.http.Close()
	}
	<-s.served
}
