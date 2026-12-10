package rex

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

func writeFakeRex(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "rex")
	script := `#!/bin/sh
while [ $# -gt 0 ]; do
  case "$1" in
    --autostart=*|--server=*) shift ;;
    --server) shift 2 ;;
    *) break ;;
  esac
done
case "$1" in
  ls)
    printf '{"sessions":[{"id":"session:abc","name":"rex-codex","cwd":"/tmp/repo","command":["codex"],"status":{"app":"codex","state":"blocked","kind":"permission","msg":"Allow test?"}}]}\n'
    ;;
  run)
    printf '{"id":"session:new","name":"new-grok","cwd":"/tmp/repo","command":["grok"],"state":"working"}\n'
    ;;
  capture)
    printf 'Allow test?\n[y/n]\n'
    ;;
  send|send-key|kill)
    exit 0
    ;;
  events)
    printf '{"type":"program_status","session":"session:abc","status":{"state":"blocked","kind":"permission","msg":"Approve git push?"}}\n'
    ;;
  *)
    exit 1
    ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake rex: %v", err)
	}
	return bin
}

func TestRexAdapterOperationsAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	adapter := &Adapter{Binary: writeFakeRex(t), Servers: []string{"unix:///tmp/fake-rex.sock"}}

	eps, err := adapter.Discover(ctx)
	if err != nil || len(eps) != 1 {
		t.Fatalf("Discover = %+v, err=%v", eps, err)
	}

	sessions, err := adapter.ListSessions(ctx, eps[0])
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %+v, err=%v", sessions, err)
	}
	if sessions[0].NativeID != "session:abc" || sessions[0].State != manager.StateNeedsApproval || sessions[0].Worker != "codex" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}

	spawned, err := adapter.SpawnSession(ctx, eps[0], manager.SpawnRequest{
		Cwd:     "/tmp/repo",
		Command: []string{"grok", "check"},
		Title:   "new-grok",
	})
	if err != nil || spawned.NativeID != "session:new" || spawned.State != manager.StateWorking {
		t.Fatalf("SpawnSession = %+v, err=%v", spawned, err)
	}

	snap, err := adapter.ReadScreen(ctx, sessions[0], 20)
	if err != nil || snap.ScreenHash == "" || snap.Text != "Allow test?\n[y/n]" {
		t.Fatalf("ReadScreen = %+v, err=%v", snap, err)
	}
	if err := adapter.SendInput(ctx, sessions[0], "hi"); err != nil {
		t.Fatalf("SendInput: %v", err)
	}
	if err := adapter.SendKeys(ctx, sessions[0], []string{"y", "enter"}); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	if err := adapter.Interrupt(ctx, sessions[0], false); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}

	evCh := make(chan manager.Event, 2)
	_ = adapter.Subscribe(ctx, eps[0], func(ev manager.Event) {
		evCh <- ev
	})
	select {
	case ev := <-evCh:
		if ev.NativeID != "session:abc" || ev.State != manager.StateNeedsApproval || ev.Detail != "Approve git push?" {
			t.Fatalf("unexpected rex event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rex event")
	}
}
