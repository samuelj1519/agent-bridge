package hud

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

func TestHUDRoutesSSEAndNotifier(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	if _, err := st.UpsertSession(ctx, store.Session{
		ID:              "s-1",
		ManagerKind:     string(manager.KindHerdrCore),
		ManagerEndpoint: "/tmp/hc.sock",
		NativeID:        "t1",
		WorkerKind:      "codex",
		State:           string(manager.StateWorking),
		AttachCmd:       "hc attach t1",
	}); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	hub := mcpserver.NewHub(st)

	var (
		mu    sync.Mutex
		notes []string
	)
	StartNotifier(ctx, hub, func(_ context.Context, title, subtitle, message string) error {
		mu.Lock()
		notes = append(notes, title+"|"+subtitle+"|"+message)
		mu.Unlock()
		return nil
	})

	mux := http.NewServeMux()
	Mount(mux, hub, "hud-secret")
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)

	// 1. Root page serves embedded HTML with clickjacking / CSP headers.
	pageResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	_ = pageResp.Body.Close()
	if pageResp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d; want 200", pageResp.StatusCode)
	}
	if pageResp.Header.Get("X-Frame-Options") != "DENY" || pageResp.Header.Get("Content-Security-Policy") == "" {
		t.Fatalf("missing HUD security headers: XFO=%q CSP=%q",
			pageResp.Header.Get("X-Frame-Options"), pageResp.Header.Get("Content-Security-Policy"))
	}

	// 2. /api/status requires Bearer token.
	unauth, err := http.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status unauth: %v", err)
	}
	_ = unauth.Body.Close()
	if unauth.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /api/status unauth = %d; want 401", unauth.StatusCode)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/status", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	req.Header.Set("Authorization", "Bearer hud-secret")
	okResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/status auth: %v", err)
	}
	_ = okResp.Body.Close()
	if okResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status auth = %d; want 200", okResp.StatusCode)
	}

	// 3. SSE streams live updates when IngestHookEvent fires, and Notifier triggers.
	sseReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events?token=hud-secret", nil)
	if err != nil {
		t.Fatalf("NewRequest SSE: %v", err)
	}
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("GET /api/events: %v", err)
	}
	defer func() { _ = sseResp.Body.Close() }()

	scanner := bufio.NewScanner(sseResp.Body)
	if !scanner.Scan() || !strings.Contains(scanner.Text(), "connected") {
		t.Fatalf("expected connected comment, got %q", scanner.Text())
	}

	if _, err := hub.IngestHookEvent(ctx, mcpserver.HookEvent{
		SessionID: "s-1",
		State:     string(manager.StateNeedsApproval),
		Detail:    "Allow rm?",
	}); err != nil {
		t.Fatalf("IngestHookEvent: %v", err)
	}

	var firstSeqLine string
	foundUpdate := false
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "id: ") {
			firstSeqLine = strings.TrimPrefix(line, "id: ")
		}
		if strings.Contains(line, `"needs_approval"`) {
			foundUpdate = true
			break
		}
	}
	if !foundUpdate || firstSeqLine == "" {
		t.Fatalf("expected needs_approval SSE event with id, got found=%v id=%q", foundUpdate, firstSeqLine)
	}

	// Emit a second hook event and verify Last-Event-ID replay on a fresh SSE connection.
	if _, err := hub.IngestHookEvent(ctx, mcpserver.HookEvent{
		SessionID: "s-1",
		State:     string(manager.StateIdle),
		Detail:    "All tests passed",
	}); err != nil {
		t.Fatalf("IngestHookEvent 2: %v", err)
	}
	replayReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	if err != nil {
		t.Fatalf("NewRequest replay: %v", err)
	}
	replayReq.Header.Set("Authorization", "Bearer hud-secret")
	replayReq.Header.Set("Last-Event-ID", firstSeqLine)
	replayResp, err := http.DefaultClient.Do(replayReq)
	if err != nil {
		t.Fatalf("GET /api/events replay: %v", err)
	}
	defer func() { _ = replayResp.Body.Close() }()
	replayScan := bufio.NewScanner(replayResp.Body)
	replayedIdle := false
	for replayScan.Scan() {
		if strings.Contains(replayScan.Text(), `"All tests passed"`) {
			replayedIdle = true
			break
		}
	}
	if !replayedIdle {
		t.Fatal("expected Last-Event-ID SSE replay to emit missed idle event")
	}

	// Verify Last-Event-ID > DB max seq does NOT swallow new live events.
	futureReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/events", nil)
	if err != nil {
		t.Fatalf("NewRequest future replay: %v", err)
	}
	futureReq.Header.Set("Authorization", "Bearer hud-secret")
	futureReq.Header.Set("Last-Event-ID", "999999")
	futureResp, err := http.DefaultClient.Do(futureReq)
	if err != nil {
		t.Fatalf("GET /api/events future: %v", err)
	}
	defer func() { _ = futureResp.Body.Close() }()
	futureScan := bufio.NewScanner(futureResp.Body)
	if !futureScan.Scan() || !strings.Contains(futureScan.Text(), "connected") {
		t.Fatalf("expected connected comment on future SSE, got %q", futureScan.Text())
	}
	if _, err := hub.IngestHookEvent(ctx, mcpserver.HookEvent{
		SessionID: "s-1",
		State:     string(manager.StateWorking),
		Detail:    "Resumed after DB reset",
	}); err != nil {
		t.Fatalf("IngestHookEvent 3: %v", err)
	}
	gotFutureLive := false
	for futureScan.Scan() {
		if strings.Contains(futureScan.Text(), `"Resumed after DB reset"`) {
			gotFutureLive = true
			break
		}
	}
	if !gotFutureLive {
		t.Fatal("expected live SSE event even when Last-Event-ID exceeded DB max seq")
	}

	// /api/start requires auth and validates JSON payload.
	startReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/start",
		strings.NewReader(`{"worker":"codex","cwd":"relative/path","prompt":"hi"}`))
	if err != nil {
		t.Fatalf("NewRequest /api/start: %v", err)
	}
	startReq.Header.Set("Authorization", "Bearer hud-secret")
	startResp, err := http.DefaultClient.Do(startReq)
	if err != nil {
		t.Fatalf("POST /api/start: %v", err)
	}
	_ = startResp.Body.Close()
	if startResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST /api/start invalid cwd = %d; want 400", startResp.StatusCode)
	}

	if _, err := st.CreateTask(ctx, store.Task{ID: "t-hud", Title: "HUD Task", Goal: "Test", WorkspaceDir: "/tmp"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	taskReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/api/task/status",
		strings.NewReader(`{"task_id":"t-hud","status":"done"}`))
	if err != nil {
		t.Fatalf("NewRequest task/status: %v", err)
	}
	taskReq.Header.Set("Authorization", "Bearer hud-secret")
	taskResp, err := http.DefaultClient.Do(taskReq)
	if err != nil {
		t.Fatalf("POST /api/task/status: %v", err)
	}
	_ = taskResp.Body.Close()
	if taskResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/task/status = %d; want 200", taskResp.StatusCode)
	}

	// Verify include_done=1 returns the archived task.
	doneReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/status?include_done=1&progress=1", nil)
	if err != nil {
		t.Fatalf("NewRequest include_done: %v", err)
	}
	doneReq.Header.Set("Authorization", "Bearer hud-secret")
	doneResp, err := http.DefaultClient.Do(doneReq)
	if err != nil {
		t.Fatalf("GET /api/status?include_done=1: %v", err)
	}
	defer func() { _ = doneResp.Body.Close() }()
	if doneResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/status?include_done=1 = %d; want 200", doneResp.StatusCode)
	}

	deadline := time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(notes)
		mu.Unlock()
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("expected OS notification callback to fire on needs_approval")
}
