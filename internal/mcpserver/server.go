package mcpserver

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// NewMCPServer builds the concise 6-tool MCP server bound to hub.
func NewMCPServer(hub *Hub, version string) *mcp.Server {
	if version == "" {
		version = "dev"
	}
	srv := mcp.NewServer(&mcp.Implementation{
		Name:    "agent-bridge",
		Version: version,
	}, nil)

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_status",
		Description: "List active tasks, worker sessions, pending approvals/failures, and handoff notes. Call first when resuming or switching User Agents.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in StatusInput) (*mcp.CallToolResult, StatusOutput, error) {
		out, err := hub.Status(ctx, in)
		return nil, out, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_start",
		Description: "Launch a worker agent (codex, grok, agy) in a local terminal manager for a task.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in StartInput) (*mcp.CallToolResult, StartOutput, error) {
		out, err := hub.Start(ctx, in)
		return nil, out, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_send",
		Description: "Send a follow-up prompt to a running worker session. Refuses blind text when waiting on approval.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in SendInput) (*mcp.CallToolResult, SendOutput, error) {
		out, err := hub.Send(ctx, in)
		return nil, out, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_approve",
		Description: "Respond to a worker approval prompt (approve_once, approve_session, deny, custom_keys), guarded by expected_screen_hash.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in ApproveInput) (*mcp.CallToolResult, ApproveOutput, error) {
		out, err := hub.Approve(ctx, in)
		return nil, out, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_inspect",
		Description: "Read cleaned recent screen output for a session, optionally save a task handoff_note or stop the worker.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in InspectInput) (*mcp.CallToolResult, InspectOutput, error) {
		out, err := hub.Inspect(ctx, in)
		return nil, out, err
	})

	mcp.AddTool(srv, &mcp.Tool{
		Name:        "bridge_watch",
		Description: "Wait in real time for a task or session to need approval/input, fail, finish a turn, or exit.",
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in WatchInput) (*mcp.CallToolResult, WatchOutput, error) {
		out, err := hub.Watch(ctx, in)
		return nil, out, err
	})

	return srv
}

// NewHTTPHandler mounts /mcp, /hooks/event, and /healthz onto a fresh ServeMux.
func NewHTTPHandler(hub *Hub, version, bearerToken string) http.Handler {
	mux := http.NewServeMux()
	Mount(mux, hub, version, bearerToken)
	return mux
}

// Mount registers /mcp (Streamable HTTP with localhost DNS-rebinding protection and Bearer auth),
// /hooks/event, and /healthz on mux.
func Mount(mux *http.ServeMux, hub *Hub, version, bearerToken string) {
	mcpServer := NewMCPServer(hub, version)
	streamable := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server {
		return mcpServer
	}, &mcp.StreamableHTTPOptions{
		StreamKeepAlive: 15 * time.Second,
	})

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "version": version})
	})
	mux.Handle("/hooks/event", requireBearer(bearerToken, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var ev HookEvent
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024)).Decode(&ev); err != nil {
			http.Error(w, "invalid json payload", http.StatusBadRequest)
			return
		}
		sessionID, err := hub.IngestHookEvent(r.Context(), ev)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "session_id": sessionID})
	})))
	mux.Handle("/mcp", requireBearer(bearerToken, streamable))
}

func requireBearer(token string, next http.Handler) http.Handler {
	expected := []byte("Bearer " + token)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if token == "" {
			next.ServeHTTP(w, r)
			return
		}
		got := []byte(strings.TrimSpace(r.Header.Get("Authorization")))
		if len(got) != len(expected) || subtle.ConstantTimeCompare(got, expected) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
