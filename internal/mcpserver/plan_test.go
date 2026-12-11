package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

func TestPlanValidationAndAtomicPatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	// 1. Cycle detection rejects 2-node and self cycles.
	if _, err := ValidatePlanNodes([]PlanNode{
		{ID: "a", Label: "A", DependsOn: []string{"b"}},
		{ID: "b", Label: "B", DependsOn: []string{"a"}},
	}); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
	if _, err := ValidatePlanNodes([]PlanNode{
		{ID: "a", Label: "A", DependsOn: []string{"a"}},
	}); err == nil {
		t.Fatal("expected self-loop error")
	}
	if _, err := ValidatePlanNodes([]PlanNode{
		{ID: "a", Label: "A", DependsOn: []string{"missing"}},
	}); err == nil {
		t.Fatal("expected unknown dependency error")
	}

	// 2. Valid DAG normalizes missing status to "pending".
	valid, err := ValidatePlanNodes([]PlanNode{
		{ID: "plan", Label: "Design"},
		{ID: "code", Label: "Implement", DependsOn: []string{"plan"}},
		{ID: "test", Label: "Verify", Status: "running", DependsOn: []string{"code"}},
	})
	if err != nil {
		t.Fatalf("ValidatePlanNodes valid: %v", err)
	}
	if valid[0].Status != "pending" || valid[1].Status != "pending" || valid[2].Status != "running" {
		t.Fatalf("unexpected normalized statuses: %+v", valid)
	}

	// 3. Atomic single-node patch + SSE task signal (empty SessionID so WatchCoordinator ignores it).
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	if _, err := st.CreateTask(ctx, store.Task{ID: "t-plan", Title: "Plan", Goal: "Test", WorkspaceDir: "/tmp"}); err != nil {
		t.Fatal(err)
	}

	hub := NewHub(st)
	ch, unsub := hub.SubscribeSignals()
	defer unsub()

	if _, err := hub.UpdateTaskPlan(ctx, "t-plan", valid); err != nil {
		t.Fatalf("UpdateTaskPlan: %v", err)
	}
	select {
	case sig := <-ch:
		if sig.TaskID != "t-plan" || sig.SessionID != "" || sig.Detail != "plan_updated" {
			t.Fatalf("unexpected plan SSE signal: %+v", sig)
		}
	case <-time.After(1 * time.Second):
		t.Fatal("timed out waiting for plan SSE signal")
	}

	patched, err := hub.PatchTaskPlanNode(ctx, "t-plan", "code", "skipped")
	if err != nil {
		t.Fatalf("PatchTaskPlanNode: %v", err)
	}
	if patched[1].Status != "skipped" || patched[0].Status != "pending" {
		t.Fatalf("unexpected patched nodes: %+v", patched)
	}
}

func TestMCPToolBudgetAndBridgeInspectPlanNodes(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if _, err := st.CreateTask(ctx, store.Task{ID: "t-mcp", Title: "MCP Task", Goal: "Goal", WorkspaceDir: "/tmp"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, store.Session{
		ID: "s-mcp", TaskID: "t-mcp", ManagerKind: string(manager.KindHerdrCore),
		ManagerEndpoint: "/tmp/fake.sock", NativeID: "t1", WorkerKind: "codex", State: string(manager.StateWorking),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, store.Session{
		ID: "s-unbound", ManagerKind: string(manager.KindHerdrCore),
		ManagerEndpoint: "/tmp/fake.sock", NativeID: "t2", WorkerKind: "codex", State: string(manager.StateWorking),
	}); err != nil {
		t.Fatal(err)
	}

	adp := &fakeAdapter{screen: "working ok"}
	hub := NewHub(st, adp)
	ts := httptest.NewServer(NewHTTPHandler(hub, "test", "secret-token"))
	defer ts.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearerRT{token: "secret-token", base: http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("MCP connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	// 1. Verify strictly 6 tools and LLM tool-definition input surface < 3600 chars (< 900 tokens, budget < 1000).
	listed, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(listed.Tools) != 6 {
		t.Fatalf("tool count = %d; want 6", len(listed.Tools))
	}
	type llmToolDef struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		InputSchema any    `json:"inputSchema"`
	}
	defs := make([]llmToolDef, 0, len(listed.Tools))
	for _, tool := range listed.Tools {
		defs = append(defs, llmToolDef{
			Name:        tool.Name,
			Description: tool.Description,
			InputSchema: tool.InputSchema,
		})
	}
	defJSON, err := json.Marshal(defs)
	if err != nil {
		t.Fatal(err)
	}
	estTokens := (len(defJSON) + 3) / 4
	if len(defJSON) >= 3600 || estTokens >= 900 {
		t.Fatalf("MCP 6-tool input definitions exceeded budget: %d chars (~%d tokens); want < 3600 chars (< 900 tokens)", len(defJSON), estTokens)
	}

	// 2. Call bridge_inspect via real MCP client with status OMITTED on PlanNode (must pass schema validation!).
	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "bridge_inspect",
		Arguments: map[string]any{
			"session_id": "s-mcp",
			"plan_nodes": []map[string]any{
				{"id": "n1", "label": "Design"},
				{"id": "n2", "label": "Code", "session_id": "s-mcp", "depends_on": []string{"n1"}},
			},
		},
	})
	if err != nil || res.IsError {
		t.Fatalf("bridge_inspect(plan_nodes omit status) failed: res=%+v err=%v", res, err)
	}

	// 3. Omitting plan_nodes preserves the saved plan.
	res2, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      "bridge_inspect",
		Arguments: map[string]any{"session_id": "s-mcp"},
	})
	if err != nil || res2.IsError {
		t.Fatalf("bridge_inspect(omit plan_nodes) failed: res=%+v err=%v", res2, err)
	}
	stOut, err := hub.Status(ctx, StatusInput{TaskID: "t-mcp"})
	if err != nil || len(stOut.Tasks) != 1 || len(stOut.Tasks[0].PlanNodes) != 2 || stOut.Tasks[0].PlanNodes[0].Status != "pending" {
		t.Fatalf("expected 2 persisted plan nodes, got %+v (err=%v)", stOut.Tasks, err)
	}

	// 4. Passing a cycle is rejected cleanly.
	resCyc, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "bridge_inspect",
		Arguments: map[string]any{
			"session_id": "s-mcp",
			"plan_nodes": []map[string]any{
				{"id": "x", "label": "X", "depends_on": []string{"y"}},
				{"id": "y", "label": "Y", "depends_on": []string{"x"}},
			},
		},
	})
	if err == nil && !resCyc.IsError {
		t.Fatal("expected cycle rejection on bridge_inspect")
	}

	// 5. Passing plan_nodes on an unbound session returns an error.
	resUnbound, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "bridge_inspect",
		Arguments: map[string]any{
			"session_id": "s-unbound",
			"plan_nodes": []map[string]any{{"id": "a", "label": "A"}},
		},
	})
	if err == nil && !resUnbound.IsError {
		t.Fatal("expected unbound session error on bridge_inspect(plan_nodes)")
	}

	// 6. Passing empty array [] clears the plan cleanly (even when terminal read fails!).
	adp.mu.Lock()
	adp.readErr = context.Canceled
	adp.mu.Unlock()
	resClear, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name: "bridge_inspect",
		Arguments: map[string]any{
			"session_id": "s-mcp",
			"plan_nodes": []any{},
		},
	})
	if err != nil || resClear.IsError {
		t.Fatalf("bridge_inspect(clear plan_nodes) failed: res=%+v err=%v", resClear, err)
	}
	stAfter, err := hub.Status(ctx, StatusInput{TaskID: "t-mcp"})
	if err != nil || len(stAfter.Tasks[0].PlanNodes) != 0 {
		t.Fatalf("expected cleared plan_nodes, got %+v", stAfter.Tasks[0].PlanNodes)
	}
}

type bearerRT struct {
	token string
	base  http.RoundTripper
}

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}
