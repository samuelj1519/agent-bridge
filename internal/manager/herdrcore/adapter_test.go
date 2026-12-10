package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

func startFakeCore(t *testing.T) (string, func(map[string]any)) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ab-hc-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "hc.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix %s: %v", sockPath, err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var (
		mu      sync.Mutex
		subConn net.Conn
	)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer func() { _ = c.Close() }()
				scanner := bufio.NewScanner(c)
				for scanner.Scan() {
					var req struct {
						ID     int             `json:"id"`
						Method string          `json:"method"`
						Params json.RawMessage `json:"params"`
					}
					if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
						return
					}
					var result any
					switch req.Method {
					case "hello":
						result = map[string]any{
							"generation": 1,
							"version":    "0.1.20",
							"framed":     false,
							"methods":    []string{"terminal.list", "terminal.get", "terminal.run", "terminal.send", "terminal.keys", "terminal.read", "events.subscribe"},
							"features":   []string{},
							"core":       map[string]any{"id": "core-test-1", "name": "test-mac"},
						}
					case "terminal.list":
						result = map[string]any{
							"hidden_finished": 0,
							"machines":        []any{},
							"terminals": []any{
								map[string]any{
									"address": "t1",
									"argv":    []string{"codex", "fix tests"},
									"cwd":     "/tmp/repo",
									"state":   "live",
									"title":   "",
									"labels":  map[string]string{"bridge.title": "Codex Repo"},
									"status":  nil,
									"records": map[string]any{
										"startup/trust": map[string]any{"app": "codex", "kind": "permission", "state": "blocked"},
									},
								},
							},
						}
					case "terminal.get":
						result = map[string]any{
							"address": "t2",
							"argv":    []string{"grok"},
							"cwd":     "/tmp/repo",
							"state":   "live",
							"title":   "Grok Task",
							"status":  map[string]any{"app": "grok", "state": "blocked", "kind": "permission", "msg": "Allow shell?"},
						}
					case "terminal.run":
						var p map[string]any
						_ = json.Unmarshal(req.Params, &p)
						result = map[string]any{
							"address": "t2",
							"argv":    []string{"grok", "research"},
							"cwd":     "/tmp/repo",
							"state":   "live",
							"name":    p["name"],
							"labels":  p["labels"],
							"status":  map[string]any{"app": "grok", "state": "working"},
						}
					case "terminal.read":
						result = map[string]any{
							"complete": true,
							"how":      "screen",
							"text":     "\x1b[33mAllow command `go test ./...`?\x1b[0m\r\n[y/n]",
						}
					case "terminal.send", "terminal.keys", "terminal.interrupt", "terminal.kill":
						result = map[string]any{"turn": 1}
					case "events.subscribe":
						result = map[string]any{"seq": 1, "terminals": []any{}}
						writeJSONLine(c, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
						mu.Lock()
						subConn = c
						mu.Unlock()
						for scanner.Scan() {
						}
						return
					}
					writeJSONLine(c, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
				}
			}(conn)
		}
	}()

	pushEvent := func(params map[string]any) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			c := subConn
			mu.Unlock()
			if c != nil {
				writeJSONLine(c, map[string]any{"jsonrpc": "2.0", "method": "event", "params": params})
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Errorf("subscriber never connected")
	}
	return sockPath, pushEvent
}

func writeJSONLine(c net.Conn, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	data = append(data, '\n')
	_, _ = c.Write(data)
}

func TestSafeTerminalName(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
	}{
		{"Live test codex worker", "live-test-codex-worker"},
		{"中文标题", ""},
		{"t7", ""},
		{"  My_Task.v1 / test  ", "my_task.v1-test"},
	} {
		if got := safeTerminalName(tc.in); got != tc.want {
			t.Fatalf("safeTerminalName(%q) = %q; want %q", tc.in, got, tc.want)
		}
	}
}

func TestAdapterOperationsAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sock, pushEvent := startFakeCore(t)
	adapter := &Adapter{SocketPaths: []string{sock}}

	eps, err := adapter.Discover(ctx)
	if err != nil || len(eps) != 1 || eps[0].ID != "core-test-1" {
		t.Fatalf("Discover = %+v, err=%v", eps, err)
	}

	// Verify Codex sub-record `records["startup/trust"]` rolls up to StateNeedsApproval!
	sessions, err := adapter.ListSessions(ctx, eps[0])
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %+v, err=%v", sessions, err)
	}
	if sessions[0].State != manager.StateNeedsApproval || sessions[0].Worker != "codex" || sessions[0].Title != "Codex Repo" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}

	spawned, err := adapter.SpawnSession(ctx, eps[0], manager.SpawnRequest{
		Cwd:     "/tmp/repo",
		Command: []string{"grok", "research"},
		Title:   "Live Grok Research 调研",
	})
	if err != nil || spawned.NativeID != "t2" || spawned.State != manager.StateWorking || spawned.Title != "Live Grok Research 调研" {
		t.Fatalf("SpawnSession = %+v, err=%v", spawned, err)
	}

	snap, err := adapter.ReadScreen(ctx, sessions[0], 20)
	if err != nil || snap.ScreenHash == "" || snap.Text != "Allow command `go test ./...`?\n[y/n]" {
		t.Fatalf("ReadScreen = %+v, err=%v", snap, err)
	}

	if err := adapter.SendInput(ctx, spawned, "continue"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if err := adapter.SendKeys(ctx, sessions[0], []string{"enter"}); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if err := adapter.Interrupt(ctx, spawned, false); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	// Test real herdr-core 0.1.20 `{type, seq, terminal, data}` notification envelope.
	subCtx, subCancel := context.WithCancel(ctx)
	evCh := make(chan manager.Event, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.Subscribe(subCtx, eps[0], func(ev manager.Event) {
			evCh <- ev
		})
	}()

	pushEvent(map[string]any{
		"type":     "status",
		"seq":      42,
		"terminal": "t2",
		"data": map[string]any{
			"status":  map[string]any{"app": "grok", "state": "blocked", "kind": "permission", "msg": "Allow shell?"},
			"records": map[string]any{},
		},
	})

	select {
	case ev := <-evCh:
		if ev.NativeID != "t2" || ev.State != manager.StateNeedsApproval || ev.Detail != "Allow shell?" {
			t.Fatalf("unexpected subscribed event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for subscribed status event")
	}

	pushEvent(map[string]any{
		"type":     "finished",
		"seq":      43,
		"terminal": "t2",
		"data":     map[string]any{"exit_code": 1, "reason": "exited"},
	})

	select {
	case ev := <-evCh:
		if ev.NativeID != "t2" || ev.Kind != manager.EventSessionExited || ev.State != manager.StateFailed {
			t.Fatalf("unexpected finished event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for finished event")
	}

	subCancel()
	if subErr := <-errCh; !errors.Is(subErr, context.Canceled) {
		t.Fatalf("Subscribe exit err = %v; want context.Canceled", subErr)
	}
}
