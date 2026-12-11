package rex

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

func writeFakeRex(t *testing.T) (string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "rex")
	logFile := filepath.Join(dir, "invocations.log")
	script := `#!/bin/sh
printf '%s\n' "$*" >> "` + logFile + `"
while [ $# -gt 0 ]; do
  case "$1" in
    --autostart=*|--server=*) shift ;;
    -S|--server) shift 2 ;;
    *) break ;;
  esac
done
case "$1" in
  whoami)
    printf '{"endpoint":"unix:///tmp/fake-rex.sock","instance_id":"inst-1","rex_version":"1.0.1"}\n'
    ;;
  ls)
    printf '{"sessions":[{"session_id":"session:main","label":"agent-bridge"}]}\n'
    ;;
  block)
    shift
    case "$1" in
      ls)
        printf '{"blocks":[{"block_id":"block:onboard","label":"Welcome","creator_name":"com.superlogical.onboarding"},{"block_id":"block:abc","label":"rex-codex","creator_name":"com.superlogical.terminal"}]}\n'
        ;;
      call)
        last=""
        for arg in "$@"; do last="$arg"; done
        if [ "$last" = "process" ]; then
          printf '{"last_exit":null,"child":{"name":"codex","argv0":"codex","cwd":"/tmp/repo"},"foreground":{"name":"codex","argv0":"codex","cwd":"/tmp/repo"}}\n'
        else
          printf '{"records":[{"state":"blocked","kind":"permission","app":"codex","effective_app":"codex","msg":"Allow test?"}]}\n'
        fi
        ;;
      close)
        exit 0
        ;;
      *)
        exit 1
        ;;
    esac
    ;;
  run)
    printf '{"block_ids":["block:new"],"window_id":"window:1"}\n'
    ;;
  capture)
    printf 'Allow test?\n[y/n]\n'
    ;;
  send|send-key)
    exit 0
    ;;
  events)
    printf '{"type":"program_status_changed","block_id":"block:abc","record":{"state":"blocked","kind":"permission","app":"codex","msg":"Approve git push?"}}\n'
    ;;
  *)
    exit 1
    ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatalf("write fake rex: %v", err)
	}
	return bin, logFile
}

func TestRexAdapterOperationsAndSubscribe(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	bin, logFile := writeFakeRex(t)
	adapter := &Adapter{Binary: bin, Servers: []string{"unix:///tmp/fake-rex.sock"}}

	eps, err := adapter.Discover(ctx)
	if err != nil || len(eps) != 1 || eps[0].Version != "1.0.1" {
		t.Fatalf("Discover = %+v, err=%v", eps, err)
	}

	sessions, err := adapter.ListSessions(ctx, eps[0])
	if err != nil || len(sessions) != 1 {
		t.Fatalf("ListSessions = %+v, err=%v", sessions, err)
	}
	if sessions[0].NativeID != "block:abc" || sessions[0].State != manager.StateNeedsApproval || sessions[0].Worker != "codex" || sessions[0].Cwd != "/tmp/repo" {
		t.Fatalf("unexpected session: %+v", sessions[0])
	}

	spawned, err := adapter.SpawnSession(ctx, eps[0], manager.SpawnRequest{
		Cwd:     "/tmp/repo",
		Command: []string{"grok", "check"},
		Title:   "new-grok",
	})
	if err != nil || spawned.NativeID != "block:new" || spawned.State != manager.StateStarting || spawned.Worker != "grok" {
		t.Fatalf("SpawnSession = %+v, err=%v", spawned, err)
	}
	if !strings.Contains(spawned.AttachCmd, "focus block:new") {
		t.Fatalf("unexpected AttachCmd: %q", spawned.AttachCmd)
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
		t.Fatalf("Interrupt(soft): %v", err)
	}
	if err := adapter.Interrupt(ctx, sessions[0], true); err != nil {
		t.Fatalf("Interrupt(force): %v", err)
	}

	// Verify SendInput invoked both `send -b block:abc -- hi` AND `send-key -b block:abc -- enter`,
	// and force Interrupt invoked `block close -- block:abc`.
	invocations, err := os.ReadFile(logFile)
	if err != nil {
		t.Fatalf("read log: %v", err)
	}
	logText := string(invocations)
	for _, want := range []string{
		"send -s block:abc -b block:abc -- hi",
		"send-key -s block:abc -b block:abc -- enter",
		"capture -s block:abc -b block:abc --trim",
		"block close -s block:abc -- block:abc",
		"--label new-grok",
		"--focus=false",
	} {
		if !strings.Contains(logText, want) {
			t.Fatalf("expected invocation containing %q; full log:\n%s", want, logText)
		}
	}

	evCh := make(chan manager.Event, 4)
	_ = adapter.Subscribe(ctx, eps[0], func(ev manager.Event) {
		evCh <- ev
	})
	select {
	case ev := <-evCh:
		if ev.NativeID != "block:abc" || ev.State != manager.StateNeedsApproval || ev.Detail != "Approve git push?" {
			t.Fatalf("unexpected rex event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for rex event")
	}
}
