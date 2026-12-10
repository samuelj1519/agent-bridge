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
	// Use a short directory under /tmp to stay well below macOS's 104-byte sun_path limit.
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
							"methods":    []string{"terminal.list", "terminal.run", "terminal.send", "terminal.keys", "terminal.read", "events.subscribe"},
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
									"title":   "Codex Repo",
									"status":  map[string]any{"app": "codex", "state": "blocked", "kind": "permission", "msg": "Run go test?"},
								},
							},
						}
					case "terminal.run":
						result = map[string]any{
							"address": "t2",
							"argv":    []string{"grok", "research"},
							"cwd":     "/tmp/repo",
							"state":   "live",
							"title":   "Grok Task",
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
						// Keep subscription open until client closes.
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

func TestAdapterOperationsAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sock, pushEvent := startFakeCore(t)
	adapter := &Adapter{SocketPaths: []string{sock}}

	eps, err := adapter.Discover(ctx)
	if err != nil || len(eps) != 1 || eps[0].ID != "core-test-1" {
		t.Fatalf("Discover = %+v, err=%v", eps, err)
	}

	sessions, err := adapter.ListSessions(ctx, eps[0])
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %+v, err=%v", sessions, err)
	}
	if sessions[0].State != manager.StateNeedsApproval || sessions[0].Worker != "codex" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}

	spawned, err := adapter.SpawnSession(ctx, eps[0], manager.SpawnRequest{
		Cwd:     "/tmp/repo",
		Command: []string{"grok", "research"},
		Title:   "Grok Task",
	})
	if err != nil || spawned.NativeID != "t2" || spawned.State != manager.StateWorking {
		t.Fatalf("SpawnSession = %+v, err=%v", spawned, err)
	}

	snap, err := adapter.ReadScreen(ctx, sessions[0], 20)
	if err != nil || snap.ScreenHash == "" || snap.Text != "Allow command `go test ./...`?\n[y/n]" {
		t.Fatalf("ReadScreen = %+v, err=%v", snap, err)
	}

	if err := adapter.SendInput(ctx, spawned, "continue"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if err := adapter.SendKeys(ctx, sessions[0], []string{"y", "enter"}); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if err := adapter.Interrupt(ctx, spawned, false); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	// Test live subscription push.
	subCtx, subCancel := context.WithCancel(ctx)
	evCh := make(chan manager.Event, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.Subscribe(subCtx, eps[0], func(ev manager.Event) {
			evCh <- ev
		})
	}()

	pushEvent(map[string]any{
		"terminal": map[string]any{
			"address": "t2",
			"argv":    []string{"grok"},
			"cwd":     "/tmp/repo",
			"state":   "live",
			"status":  map[string]any{"app": "grok", "state": "blocked", "kind": "permission", "msg": "Allow shell?"},
		},
	})

	select {
	case ev := <-evCh:
		if ev.NativeID != "t2" || ev.State != manager.StateNeedsApproval || ev.Detail != "Allow shell?" {
			t.Fatalf("unexpected subscribed event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for subscribed event")
	}

	subCancel()
	if subErr := <-errCh; !errors.Is(subErr, context.Canceled) {
		t.Fatalf("Subscribe exit err = %v; want context.Canceled", subErr)
	}
}
