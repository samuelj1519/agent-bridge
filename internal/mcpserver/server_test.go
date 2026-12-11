package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

type fakeAdapter struct {
	mu       sync.Mutex
	sessions []manager.Session
	screen   string
	readErr  error
	sendErr  error
	sentText []string
	sentKeys [][]string
	subFn    func(manager.Event)
	subReady chan struct{}
}

func (f *fakeAdapter) Kind() manager.Kind { return manager.KindHerdrCore }

func (f *fakeAdapter) Discover(context.Context) ([]manager.Endpoint, error) {
	return []manager.Endpoint{{Kind: manager.KindHerdrCore, ID: "fake-core", Address: "/tmp/fake.sock", Version: "0.1.20"}}, nil
}

func (f *fakeAdapter) ListSessions(context.Context, manager.Endpoint) ([]manager.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]manager.Session, len(f.sessions))
	copy(out, f.sessions)
	return out, nil
}

func (f *fakeAdapter) SpawnSession(_ context.Context, ep manager.Endpoint, req manager.SpawnRequest) (manager.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	sess := manager.Session{
		Manager:   manager.KindHerdrCore,
		Endpoint:  ep.Address,
		NativeID:  "t1",
		Title:     req.Title,
		Worker:    req.Labels["bridge.worker"],
		Cwd:       req.Cwd,
		State:     manager.StateWorking,
		AttachCmd: "hc attach t1",
		UpdatedAt: time.Now().UTC(),
	}
	f.sessions = append(f.sessions, sess)
	return sess, nil
}

func (f *fakeAdapter) SendInput(_ context.Context, _ manager.Session, text string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.sendErr != nil {
		return f.sendErr
	}
	f.sentText = append(f.sentText, text)
	return nil
}

func (f *fakeAdapter) SendKeys(_ context.Context, _ manager.Session, keys []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sentKeys = append(f.sentKeys, keys)
	return nil
}

func (f *fakeAdapter) Interrupt(context.Context, manager.Session, bool) error { return nil }

func (f *fakeAdapter) ReadScreen(context.Context, manager.Session, int) (manager.ScreenSnapshot, error) {
	f.mu.Lock()
	text := f.screen
	readErr := f.readErr
	f.mu.Unlock()
	if readErr != nil {
		return manager.ScreenSnapshot{}, readErr
	}
	return manager.ScreenSnapshot{
		Text:       text,
		ScreenHash: manager.HashScreen(text),
		CapturedAt: time.Now().UTC(),
	}, nil
}

func (f *fakeAdapter) Subscribe(ctx context.Context, _ manager.Endpoint, onEvent func(manager.Event)) error {
	f.mu.Lock()
	f.subFn = onEvent
	ready := f.subReady
	f.mu.Unlock()
	if ready != nil {
		close(ready)
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestHubEndToEndWorkflow(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fake := &fakeAdapter{
		screen:   "Allow running `go test ./...`?\n[y/n]",
		subReady: make(chan struct{}),
	}
	hub := NewHub(st, fake)
	if n := hub.StartSubscriptions(ctx); n != 1 {
		t.Fatalf("StartSubscriptions = %d; want 1", n)
	}
	<-fake.subReady

	// 1. Start a worker from User Agent A (Codex).
	started, err := hub.Start(ctx, StartInput{
		Worker:    "codex",
		Cwd:       "/tmp/repo",
		Prompt:    "run unit tests",
		UserAgent: "codex",
	})
	if err != nil || started.TaskID == "" || started.SessionID == "" {
		t.Fatalf("Start = %+v, err=%v", started, err)
	}

	// 2. Send a follow-up with idempotency key and verify duplicate suppression.
	s1, err := hub.Send(ctx, SendInput{SessionID: started.SessionID, Text: "focus on auth", IdempotencyKey: "k1"})
	if err != nil || !s1.Sent || s1.Duplicate {
		t.Fatalf("Send(1) = %+v, err=%v", s1, err)
	}
	s2, err := hub.Send(ctx, SendInput{SessionID: started.SessionID, Text: "focus on auth", IdempotencyKey: "k1"})
	if err != nil || s2.Sent || !s2.Duplicate {
		t.Fatalf("Send(dup) = %+v, err=%v", s2, err)
	}

	// 3. Watch wakes in real time when the manager pushes a needs_approval event.
	watchDone := make(chan WatchOutput, 1)
	go func() {
		out, wErr := hub.Watch(ctx, WatchInput{TaskID: started.TaskID, TimeoutSec: 5})
		if wErr != nil {
			t.Errorf("Watch: %v", wErr)
		}
		watchDone <- out
	}()
	time.Sleep(20 * time.Millisecond)
	fake.mu.Lock()
	fn := fake.subFn
	fake.mu.Unlock()
	fn(manager.Event{
		Manager:   manager.KindHerdrCore,
		Endpoint:  "/tmp/fake.sock",
		NativeID:  "t1",
		Kind:      manager.EventStateChanged,
		State:     manager.StateNeedsApproval,
		Detail:    "Allow go test",
		Timestamp: time.Now().UTC(),
	})

	watched := <-watchDone
	if watched.TimedOut || watched.State != string(manager.StateNeedsApproval) || watched.ScreenHash == "" || watched.Alert == nil {
		t.Fatalf("unexpected WatchOutput: %+v", watched)
	}

	// 4. Stale screen hash is rejected safely; matching hash succeeds.
	if _, err := hub.Approve(ctx, ApproveInput{
		SessionID:          started.SessionID,
		Decision:           "approve_once",
		ExpectedScreenHash: "stale-hash",
	}); !errors.Is(err, manager.ErrScreenChanged) {
		t.Fatalf("Approve(stale) err = %v; want ErrScreenChanged", err)
	}

	approved, err := hub.Approve(ctx, ApproveInput{
		SessionID:          started.SessionID,
		Decision:           "approve_once",
		ExpectedScreenHash: watched.ScreenHash,
	})
	if err != nil || !approved.Applied {
		t.Fatalf("Approve(valid) = %+v, err=%v", approved, err)
	}

	// 5. Save handoff note and simulate User Agent B (Antigravity) calling bridge_status.
	if _, err := hub.Inspect(ctx, InspectInput{
		SessionID:   started.SessionID,
		HandoffNote: "Approved go test, waiting for pass",
		UserAgent:   "antigravity",
	}); err != nil {
		t.Fatalf("Inspect: %v", err)
	}

	status, err := hub.Status(ctx, StatusInput{TaskID: started.TaskID})
	if err != nil || len(status.Tasks) != 1 || status.Tasks[0].HandoffSummary != "Approved go test, waiting for pass" {
		t.Fatalf("Status after switch = %+v, err=%v", status, err)
	}
}

func TestHTTPHandlerAuthAndMCPListTools(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	hub := NewHub(st, &fakeAdapter{screen: "ready"})
	ts := httptest.NewServer(NewHTTPHandler(hub, "0.1.0-test", "secret-token"))
	t.Cleanup(ts.Close)

	// Unauthenticated /mcp must fail with 401.
	resp, err := http.Get(ts.URL + "/mcp")
	if err != nil {
		t.Fatalf("GET /mcp: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /mcp without token = %d; want 401", resp.StatusCode)
	}

	// /healthz returns 200.
	hresp, err := http.Get(ts.URL + "/healthz")
	if err != nil {
		t.Fatalf("GET /healthz: %v", err)
	}
	_ = hresp.Body.Close()
	if hresp.StatusCode != http.StatusOK {
		t.Fatalf("GET /healthz = %d; want 200", hresp.StatusCode)
	}

	// Real official MCP client connects with Bearer token and lists the 6 tools.
	authClient := &http.Client{
		Transport: bearerTransport{token: "secret-token", base: http.DefaultTransport},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   ts.URL + "/mcp",
		HTTPClient: authClient,
	}, nil)
	if err != nil {
		t.Fatalf("MCP client.Connect: %v", err)
	}
	defer func() { _ = session.Close() }()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("ListTools: %v", err)
	}
	if len(tools.Tools) != 6 {
		t.Fatalf("ListTools count = %d; want 6", len(tools.Tools))
	}

	// Verify /hooks/event requires auth and ingests structured hook updates.
	if _, err := hub.Start(ctx, StartInput{Worker: "codex", Cwd: "/tmp/repo", Prompt: "check"}); err != nil {
		t.Fatalf("Start: %v", err)
	}
	hookReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/hooks/event",
		strings.NewReader(`{"native_id":"t1","state":"needs_approval","detail":"hook approval"}`))
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	hookReq.Header.Set("Authorization", "Bearer secret-token")
	hookReq.Header.Set("Content-Type", "application/json")
	hookResp, err := http.DefaultClient.Do(hookReq)
	if err != nil {
		t.Fatalf("POST /hooks/event: %v", err)
	}
	_ = hookResp.Body.Close()
	if hookResp.StatusCode != http.StatusOK {
		t.Fatalf("POST /hooks/event status = %d; want 200", hookResp.StatusCode)
	}

	// Verify invalid hook state is rejected.
	badHookReq, err := http.NewRequestWithContext(ctx, http.MethodPost, ts.URL+"/hooks/event",
		strings.NewReader(`{"native_id":"t1","state":"bogus_state"}`))
	if err != nil {
		t.Fatalf("NewRequest bad hook: %v", err)
	}
	badHookReq.Header.Set("Authorization", "Bearer secret-token")
	badHookResp, err := http.DefaultClient.Do(badHookReq)
	if err != nil {
		t.Fatalf("POST bad /hooks/event: %v", err)
	}
	_ = badHookResp.Body.Close()
	if badHookResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("POST bad /hooks/event status = %d; want 400", badHookResp.StatusCode)
	}

	// Verify DNS rebinding (non-loopback Host) and non-loopback Origin are blocked with 403.
	rebindReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/healthz", nil)
	if err != nil {
		t.Fatalf("NewRequest rebind: %v", err)
	}
	rebindReq.Host = "evil.example:4792"
	rebindResp, err := http.DefaultClient.Do(rebindReq)
	if err != nil {
		t.Fatalf("GET rebind: %v", err)
	}
	_ = rebindResp.Body.Close()
	if rebindResp.StatusCode != http.StatusForbidden {
		t.Fatalf("rebind Host status = %d; want 403", rebindResp.StatusCode)
	}

	originReq, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/healthz", nil)
	if err != nil {
		t.Fatalf("NewRequest origin: %v", err)
	}
	originReq.Header.Set("Origin", "https://evil.example")
	originResp, err := http.DefaultClient.Do(originReq)
	if err != nil {
		t.Fatalf("GET origin: %v", err)
	}
	_ = originResp.Body.Close()
	if originResp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil Origin status = %d; want 403", originResp.StatusCode)
	}
}

func TestInspectApproveHashParityAndSendRollback(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	// 35-line screen (> approvalHashLines=25) with a [y/n] prompt at the bottom.
	var lines []string
	for i := 0; i < 33; i++ {
		lines = append(lines, "build log line")
	}
	lines = append(lines, "Allow running `go test ./...`?", "[y/n]")
	fake := &fakeAdapter{screen: strings.Join(lines, "\n")}
	hub := NewHub(st, fake)

	started, err := hub.Start(ctx, StartInput{Worker: "codex", Cwd: "/tmp/repo", Prompt: "test"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}

	// Inspect(lines=40) hash must match Approve(25 lines).
	insp, err := hub.Inspect(ctx, InspectInput{SessionID: started.SessionID, Lines: 40})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if approved, err := hub.Approve(ctx, ApproveInput{
		SessionID:          started.SessionID,
		Decision:           "approve_once",
		ExpectedScreenHash: insp.ScreenHash,
	}); err != nil || !approved.Applied {
		t.Fatalf("Approve using Inspect hash failed: out=%+v err=%v", approved, err)
	}

	// Transient SendInput error must release idempotency_key so retry succeeds.
	fake.sendErr = errors.New("socket busy")
	if _, err := hub.Send(ctx, SendInput{SessionID: started.SessionID, Text: "retry me", IdempotencyKey: "k-retry"}); err == nil {
		t.Fatal("expected transient Send error")
	}
	fake.sendErr = nil
	res, err := hub.Send(ctx, SendInput{SessionID: started.SessionID, Text: "retry me", IdempotencyKey: "k-retry"})
	if err != nil || !res.Sent || res.Duplicate {
		t.Fatalf("retry Send after transient error = %+v, err=%v; want Sent=true Duplicate=false", res, err)
	}
}

func TestPostApproveWatchDoesNotRefireAndTaskArchival(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	fake := &fakeAdapter{screen: "Allow test? [y/n]"}
	hub := NewHub(st, fake)

	// Relative cwd must be rejected.
	if _, err := hub.Start(ctx, StartInput{Worker: "codex", Cwd: "relative/dir", Prompt: "hi"}); err == nil {
		t.Fatal("expected relative cwd to be rejected")
	}

	started, err := hub.Start(ctx, StartInput{Worker: "codex", Cwd: "/tmp/repo", Prompt: "run"})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if err := st.UpdateSessionState(ctx, started.SessionID, string(manager.StateNeedsApproval), ""); err != nil {
		t.Fatalf("UpdateSessionState: %v", err)
	}
	insp, err := hub.Inspect(ctx, InspectInput{SessionID: started.SessionID})
	if err != nil {
		t.Fatalf("Inspect: %v", err)
	}
	if _, err := hub.Approve(ctx, ApproveInput{
		SessionID:          started.SessionID,
		Decision:           "approve_once",
		ExpectedScreenHash: insp.ScreenHash,
	}); err != nil {
		t.Fatalf("Approve: %v", err)
	}

	// Immediate Watch and Status(Sync) after Approve must NOT revert back to stale needs_approval
	// while the lagging backend still reports blocked on the exact same prompt screen.
	fake.mu.Lock()
	fake.sessions[0].State = manager.StateNeedsApproval
	fake.mu.Unlock()
	postApproveStatus, err := hub.Status(ctx, StatusInput{})
	if err != nil || len(postApproveStatus.Sessions) != 1 || postApproveStatus.Sessions[0].State != string(manager.StateWorking) {
		t.Fatalf("Status immediately after Approve = %+v, err=%v; want state=working (grace suppresses stale prompt)", postApproveStatus.Sessions, err)
	}

	// Once the screen changes to a genuinely new approval prompt, Status must surface needs_approval immediately.
	fake.mu.Lock()
	fake.screen = "Allow second command?\n› 1. Allow once\n  2. Deny"
	fake.mu.Unlock()
	newPromptStatus, err := hub.Status(ctx, StatusInput{})
	if err != nil || len(newPromptStatus.Sessions) != 1 || newPromptStatus.Sessions[0].State != string(manager.StateNeedsApproval) {
		t.Fatalf("Status on new prompt after Approve = %+v, err=%v; want state=needs_approval", newPromptStatus.Sessions, err)
	}

	// Re-approve the second prompt and confirm immediate Watch does not refire.
	if _, err := hub.Approve(ctx, ApproveInput{
		SessionID:          started.SessionID,
		Decision:           "approve_once",
		ExpectedScreenHash: newPromptStatus.Sessions[0].ScreenHash,
	}); err != nil {
		t.Fatalf("Approve(2): %v", err)
	}
	watchOut, err := hub.Watch(ctx, WatchInput{SessionID: started.SessionID, TimeoutSec: 1})
	if err != nil || !watchOut.TimedOut {
		t.Fatalf("Watch immediately after Approve = %+v, err=%v; want TimedOut=true (not stale needs_approval)", watchOut, err)
	}

	// Vanished backend session reconciles to exited on Sync (ensure updated_at < sync snapshotAt).
	time.Sleep(5 * time.Millisecond)
	fake.mu.Lock()
	fake.sessions = nil
	fake.readErr = errors.New("terminal closed")
	fake.mu.Unlock()
	if _, err := hub.Sync(ctx); err != nil {
		t.Fatalf("Sync: %v", err)
	}
	gotSess, err := st.GetSession(ctx, started.SessionID)
	if err != nil || gotSess.State != string(manager.StateExited) {
		t.Fatalf("after Sync vanished session = %+v, err=%v; want exited", gotSess, err)
	}

	// Inspect with handoff_note + task_status=done succeeds even when ReadScreen fails on closed terminal.
	doneOut, err := hub.Inspect(ctx, InspectInput{
		SessionID:   started.SessionID,
		HandoffNote: "All tests passed",
		TaskStatus:  "done",
	})
	if err != nil || doneOut.TaskStatus != "done" || doneOut.HandoffNote != "All tests passed" {
		t.Fatalf("Inspect archive on closed terminal = %+v, err=%v", doneOut, err)
	}

	status, err := hub.Status(ctx, StatusInput{})
	if err != nil || len(status.Tasks) != 0 || len(status.Sessions) != 0 {
		t.Fatalf("Status after archiving task = %+v, err=%v; want 0 active tasks and 0 archived task sessions", status, err)
	}

	// Starting a new session on recycled native_id 't1' must NOT inherit stale 'exited' state,
	// and Inspect(stop=true) when terminal closes during stop must succeed gracefully.
	started2, err := hub.Start(ctx, StartInput{Worker: "codex", Cwd: "/tmp/repo", Prompt: "stop me"})
	if err != nil {
		t.Fatalf("Start(2): %v", err)
	}
	if started2.State != string(manager.StateWorking) {
		t.Fatalf("Start(2) recycled native_id inherited stale state %q; want working", started2.State)
	}
	if stopOut, err := hub.Inspect(ctx, InspectInput{SessionID: started2.SessionID, Stop: true}); err != nil || !stopOut.Stopped {
		t.Fatalf("Inspect(stop=true) on closed terminal = %+v, err=%v; want Stopped=true", stopOut, err)
	}
}

type bearerTransport struct {
	token string
	base  http.RoundTripper
}

func (b bearerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.Header.Set("Authorization", "Bearer "+b.token)
	return b.base.RoundTrip(clone)
}
