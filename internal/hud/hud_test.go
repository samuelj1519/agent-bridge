package hud

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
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
	"github.com/samuelj1519/agent-bridge/internal/worker"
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

type fakeANSIAdapter struct {
	mu      sync.Mutex
	kind    manager.Kind
	screens map[string]string
}

func (f *fakeANSIAdapter) Kind() manager.Kind { return f.kind }
func (f *fakeANSIAdapter) Discover(context.Context) ([]manager.Endpoint, error) {
	return nil, nil
}
func (f *fakeANSIAdapter) ListSessions(context.Context, manager.Endpoint) ([]manager.Session, error) {
	return nil, nil
}
func (f *fakeANSIAdapter) SpawnSession(context.Context, manager.Endpoint, manager.SpawnRequest) (manager.Session, error) {
	return manager.Session{}, nil
}
func (f *fakeANSIAdapter) SendInput(context.Context, manager.Session, string) error { return nil }
func (f *fakeANSIAdapter) SendKeys(context.Context, manager.Session, []string) error {
	return nil
}
func (f *fakeANSIAdapter) Interrupt(context.Context, manager.Session, bool) error { return nil }
func (f *fakeANSIAdapter) Subscribe(context.Context, manager.Endpoint, func(manager.Event)) error {
	return nil
}

func (f *fakeANSIAdapter) ReadScreen(_ context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	f.mu.Lock()
	raw, ok := f.screens[sess.NativeID]
	f.mu.Unlock()
	if !ok {
		return manager.ScreenSnapshot{}, fmt.Errorf("missing native session %s", sess.NativeID)
	}
	cleaned := worker.CleanScreen(raw, lines)
	return manager.ScreenSnapshot{Text: cleaned, ScreenHash: manager.HashScreen(cleaned)}, nil
}

func (f *fakeANSIAdapter) ReadScreenANSI(_ context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	f.mu.Lock()
	raw, ok := f.screens[sess.NativeID]
	f.mu.Unlock()
	if !ok {
		return manager.ScreenSnapshot{}, fmt.Errorf("missing native session %s", sess.NativeID)
	}
	cleaned := worker.CleanScreen(raw, lines)
	ansi := worker.SanitizeANSI(raw, lines)
	return manager.ScreenSnapshot{
		Text:       cleaned,
		ANSIText:   ansi,
		ANSI:       true,
		ScreenHash: manager.HashScreen(cleaned),
	}, nil
}

func TestInspectANSIAndBatch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer func() { _ = st.Close() }()

	// Build a 40-line screen so lines 1..15 sit above the 25-line approval hash window.
	buildLines := func(topLine string) string {
		lines := make([]string, 0, 40)
		lines = append(lines, "\x1b[32m"+topLine+"\x1b[0m")
		for i := 2; i <= 40; i++ {
			lines = append(lines, fmt.Sprintf("\x1b[36mline-%02d\x1b[0m", i))
		}
		return strings.Join(lines, "\n")
	}

	adp := &fakeANSIAdapter{
		kind: manager.KindHerdr,
		screens: map[string]string{
			"p1": buildLines("top-v1"),
			"p2": "Allow tool run?\n› 1. Allow\n  2. Deny",
		},
	}
	hub := mcpserver.NewHub(st, adp)
	for _, s := range []store.Session{
		{ID: "s-1", ManagerKind: string(manager.KindHerdr), ManagerEndpoint: "/tmp/h.sock", NativeID: "p1", WorkerKind: "agy", State: string(manager.StateWorking)},
		{ID: "s-2", ManagerKind: string(manager.KindHerdr), ManagerEndpoint: "/tmp/h.sock", NativeID: "p2", WorkerKind: "codex", State: string(manager.StateNeedsApproval)},
	} {
		if _, err := st.UpsertSession(ctx, s); err != nil {
			t.Fatalf("UpsertSession(%s): %v", s.ID, err)
		}
	}

	mux := http.NewServeMux()
	Mount(mux, hub, "hud-secret")
	ts := httptest.NewServer(mcpserver.LocalhostGuard(mux))
	defer ts.Close()

	postJSON := func(path, body string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatalf("NewRequest %s: %v", path, err)
		}
		req.Header.Set("Authorization", "Bearer hud-secret")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer func() { _ = resp.Body.Close() }()
		var buf strings.Builder
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			buf.WriteString(sc.Text())
		}
		return resp, []byte(buf.String())
	}

	// 1. /api/inspect with ansi:true returns ANSI text while preserving exact 25-line screen_hash parity.
	respPlain, rawPlain := postJSON("/api/inspect", `{"session_id":"s-1","lines":40,"ansi":false}`)
	respANSI, rawANSI := postJSON("/api/inspect", `{"session_id":"s-1","lines":40,"ansi":true}`)
	if respPlain.StatusCode != http.StatusOK || respANSI.StatusCode != http.StatusOK {
		t.Fatalf("inspect status plain=%d ansi=%d", respPlain.StatusCode, respANSI.StatusCode)
	}
	var outPlain, outANSI mcpserver.InspectScreenOutput
	if err := json.Unmarshal(rawPlain, &outPlain); err != nil {
		t.Fatalf("unmarshal plain: %v", err)
	}
	if err := json.Unmarshal(rawANSI, &outANSI); err != nil {
		t.Fatalf("unmarshal ansi: %v", err)
	}
	if !outANSI.ANSI || !strings.Contains(outANSI.ANSIScreen, "\x1b[32mtop-v1\x1b[0m") {
		t.Fatalf("expected ANSI screen, got %+v", outANSI)
	}
	if outPlain.ScreenHash != outANSI.ScreenHash {
		t.Fatalf("25-line screen_hash mismatch: plain=%s ansi=%s", outPlain.ScreenHash, outANSI.ScreenHash)
	}
	if outPlain.RenderHash == "" || outANSI.RenderHash == "" || outPlain.RenderHash == outANSI.RenderHash {
		t.Fatalf("expected distinct non-empty render hashes: plain=%s ansi=%s", outPlain.RenderHash, outANSI.RenderHash)
	}

	// 2. /api/inspect/batch dedupes, handles known_hashes, bypasses unchanged on active alert, and isolates errors.
	_, rawBatch := postJSON("/api/inspect/batch", fmt.Sprintf(
		`{"session_ids":["s-1","s-1","s-2","s-missing"],"lines":40,"ansi":true,"known_hashes":{"s-1":%q,"s-2":"any"}}`,
		outANSI.RenderHash,
	))
	var batch mcpserver.InspectBatchOutput
	if err := json.Unmarshal(rawBatch, &batch); err != nil {
		t.Fatalf("unmarshal batch: %v", err)
	}
	if len(batch.Items) != 3 {
		t.Fatalf("batch len = %d; want 3 (deduped)", len(batch.Items))
	}
	if !batch.Items[0].Unchanged || batch.Items[0].Screen != "" || batch.Items[0].ScreenHash != outANSI.ScreenHash {
		t.Fatalf("s-1 item = %+v; want unchanged=true with 25-line screen_hash", batch.Items[0])
	}
	if batch.Items[1].Unchanged || batch.Items[1].Alert == nil {
		t.Fatalf("s-2 item = %+v; want active alert to bypass unchanged", batch.Items[1])
	}
	if batch.Items[2].Error == "" {
		t.Fatalf("s-missing item = %+v; want isolated error", batch.Items[2])
	}

	// 3. Changing line 1 (above the 25-line approval hash window) MUST invalidate render_hash even with ansi:false.
	adp.mu.Lock()
	adp.screens["p1"] = buildLines("top-v2")
	adp.mu.Unlock()
	_, rawBatch2 := postJSON("/api/inspect/batch", fmt.Sprintf(
		`{"session_ids":["s-1"],"lines":40,"ansi":false,"known_hashes":{"s-1":%q}}`,
		outPlain.RenderHash,
	))
	var batch2 mcpserver.InspectBatchOutput
	if err := json.Unmarshal(rawBatch2, &batch2); err != nil {
		t.Fatalf("unmarshal batch2: %v", err)
	}
	if batch2.Items[0].Unchanged || batch2.Items[0].ScreenHash != outPlain.ScreenHash || !strings.Contains(batch2.Items[0].Screen, "top-v2") {
		t.Fatalf("upper-viewport change was missed or broke screen_hash: %+v", batch2.Items[0])
	}

	// 4. Reject >8 sessions and allow empty batch.
	respTooMany, _ := postJSON("/api/inspect/batch", `{"session_ids":["1","2","3","4","5","6","7","8","9"]}`)
	if respTooMany.StatusCode != http.StatusBadRequest {
		t.Fatalf("batch >8 status = %d; want 400", respTooMany.StatusCode)
	}
	respEmpty, rawEmpty := postJSON("/api/inspect/batch", `{"session_ids":[]}`)
	if respEmpty.StatusCode != http.StatusOK || !strings.Contains(string(rawEmpty), `"items":[]`) {
		t.Fatalf("empty batch = %d %s", respEmpty.StatusCode, string(rawEmpty))
	}
}
