package herdr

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

func startFakeHerdr(t *testing.T) (string, func(map[string]any)) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "ab-herdr-")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sockPath := filepath.Join(dir, "herdr.sock")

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
				if !scanner.Scan() {
					return
				}
				var req wireRequest
				if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
					return
				}
				var result any
				switch req.Method {
				case "ping":
					result = map[string]any{"type": "pong", "version": "0.9.5", "protocol": 22}
				case "agent.list":
					result = map[string]any{
						"type": "agent_list",
						"agents": []any{
							map[string]any{
								"pane_id":        "w2B:p1",
								"workspace_id":   "w2B",
								"agent":          "agy",
								"agent_status":   "blocked",
								"cwd":            "/tmp/repo",
								"foreground_cwd": "/tmp/repo",
							},
						},
					}
				case "workspace.create":
					result = map[string]any{"type": "workspace_created", "pane_id": "w9:p1"}
				case "agent.start", "agent.prompt", "agent.send_keys":
					result = map[string]any{"type": "ok"}
				case "agent.read":
					params, _ := req.Params.(map[string]any)
					format, _ := params["format"].(string)
					text := "Allow tool run?\n› 1. Allow\n  2. Deny"
					if format == "ansi" {
						text = "\x1b[1;33mAllow tool run?\x1b[0m\n\x1b[36m› 1. Allow\x1b[0m\n  2. Deny"
					}
					result = map[string]any{
						"type": "pane_read",
						"read": map[string]any{
							"pane_id": "w2B:p1",
							"text":    text,
						},
					}
				case "events.subscribe":
					_ = writeLine(c, map[string]any{"id": req.ID, "result": map[string]any{"type": "subscription_started"}})
					mu.Lock()
					subConn = c
					mu.Unlock()
					for scanner.Scan() {
					}
					return
				}
				// Protocol 22 closes the socket after a single response.
				_ = writeLine(c, map[string]any{"id": req.ID, "result": result})
			}(conn)
		}
	}()

	pushEvent := func(ev map[string]any) {
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			c := subConn
			mu.Unlock()
			if c != nil {
				_ = writeLine(c, ev)
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Errorf("herdr subscriber never connected")
	}
	return sockPath, pushEvent
}

func TestHerdrAdapterAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	sock, pushEvent := startFakeHerdr(t)
	adapter := &Adapter{SocketPaths: []string{sock}}

	eps, err := adapter.Discover(ctx)
	if err != nil || len(eps) != 1 || eps[0].Version != "0.9.5" {
		t.Fatalf("Discover = %+v, err=%v", eps, err)
	}

	sessions, err := adapter.ListSessions(ctx, eps[0])
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %+v, err=%v", sessions, err)
	}
	if sessions[0].NativeID != "w2B:p1" || sessions[0].Worker != "agy" || sessions[0].State != manager.StateNeedsApproval {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}

	spawned, err := adapter.SpawnSession(ctx, eps[0], manager.SpawnRequest{
		Cwd:     "/tmp/repo",
		Command: []string{"codex", "review"},
		Title:   "review",
	})
	if err != nil || spawned.NativeID != "w9:p1" || spawned.Worker != "codex" {
		t.Fatalf("SpawnSession = %+v, err=%v", spawned, err)
	}

	snap, err := adapter.ReadScreen(ctx, sessions[0], 20)
	if err != nil || snap.ScreenHash == "" || snap.Text == "" {
		t.Fatalf("ReadScreen = %+v, err=%v", snap, err)
	}
	ansiSnap, err := adapter.ReadScreenANSI(ctx, sessions[0], 20)
	if err != nil || !ansiSnap.ANSI || ansiSnap.ANSIText == "" {
		t.Fatalf("ReadScreenANSI = %+v, err=%v", ansiSnap, err)
	}
	if ansiSnap.Text != snap.Text || ansiSnap.ScreenHash != snap.ScreenHash {
		t.Fatalf("ReadScreenANSI parity mismatch: ansi=(%q,%s) plain=(%q,%s)", ansiSnap.Text, ansiSnap.ScreenHash, snap.Text, snap.ScreenHash)
	}
	if err := adapter.SendInput(ctx, sessions[0], "hello"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if err := adapter.SendKeys(ctx, sessions[0], []string{"enter"}); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if err := adapter.Interrupt(ctx, sessions[0], false); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	subCtx, subCancel := context.WithCancel(ctx)
	evCh := make(chan manager.Event, 4)
	errCh := make(chan error, 1)
	go func() {
		errCh <- adapter.Subscribe(subCtx, eps[0], func(ev manager.Event) {
			evCh <- ev
		})
	}()

	pushEvent(map[string]any{
		"event": "pane.agent_status_changed",
		"data": map[string]any{
			"pane_id":      "w2B:p1",
			"workspace_id": "w2B",
			"agent_status": "blocked",
			"title":        "Needs permission",
		},
	})

	select {
	case ev := <-evCh:
		if ev.NativeID != "w2B:p1" || ev.State != manager.StateNeedsApproval || ev.Detail != "Needs permission" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for herdr event")
	}

	subCancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("Subscribe exit err = %v; want context.Canceled", err)
	}
}
