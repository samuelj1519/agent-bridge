package main

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

type failingWriter struct {
	err error
}

func (w failingWriter) Write([]byte) (int, error) {
	return 0, w.err
}

func TestRunHelpAndVersion(t *testing.T) {
	for _, tc := range []struct {
		name         string
		args         []string
		wantContains string
	}{
		{"no args prints help", nil, "Usage:"},
		{"--help prints help", []string{"--help"}, "daemon"},
		{"-h prints help", []string{"-h"}, "watch"},
		{"--version prints version", []string{"--version"}, ""},
		{"-V prints version", []string{"-V"}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			if err := run(context.Background(), tc.args, &stdout); err != nil {
				t.Fatalf("run(%v) error = %v", tc.args, err)
			}
			out := strings.TrimSpace(stdout.String())
			if out == "" {
				t.Fatalf("run(%v) printed empty output", tc.args)
			}
			if tc.wantContains != "" && !strings.Contains(out, tc.wantContains) {
				t.Fatalf("run(%v) stdout = %q; want substring %q", tc.args, out, tc.wantContains)
			}
		})
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"bogus"}, &stdout); !errors.Is(err, ErrUnknownCommand) {
		t.Fatalf("run(bogus) error = %v; want ErrUnknownCommand", err)
	}
}

func TestRunThinCLIStatusAgainstDaemon(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	tmp := t.TempDir()
	st, err := store.Open(ctx, filepath.Join(tmp, "bridge.sqlite"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	tokenPath := filepath.Join(tmp, "token")
	if err := os.WriteFile(tokenPath, []byte("cli-test-token\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}

	hub := mcpserver.NewHub(st)
	ts := httptest.NewServer(mcpserver.NewHTTPHandler(hub, "test", "cli-test-token"))
	t.Cleanup(ts.Close)

	t.Setenv("AGENT_BRIDGE_TOKEN", "")
	var stdout bytes.Buffer
	if err := run(ctx, []string{"status", "--url", ts.URL + "/mcp", "--token-file", tokenPath}, &stdout); err != nil {
		t.Fatalf("run(status) error = %v", err)
	}
	if !strings.Contains(stdout.String(), `"tasks"`) || !strings.Contains(stdout.String(), `"sessions"`) {
		t.Fatalf("unexpected status output:\n%s", stdout.String())
	}
}

func TestRunDaemonLifecycle(t *testing.T) {
	tmp := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	var stdout bytes.Buffer
	err := run(ctx, []string{
		"daemon",
		"--listen", "127.0.0.1:0",
		"--db", filepath.Join(tmp, "bridge.sqlite"),
		"--token-file", filepath.Join(tmp, "token"),
		"--hc-socket", filepath.Join(tmp, "nonexistent-hc.sock"),
		"--herdr-socket", filepath.Join(tmp, "nonexistent-herdr.sock"),
		"--no-notify",
	}, &stdout)
	if err != nil {
		t.Fatalf("run(daemon) error = %v", err)
	}
	if !strings.Contains(stdout.String(), "agent-bridge daemon listening on http://127.0.0.1:") {
		t.Fatalf("unexpected daemon output: %q", stdout.String())
	}
}

func TestRunCanceledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var stdout bytes.Buffer
	if err := run(ctx, []string{"--help"}, &stdout); !errors.Is(err, context.Canceled) {
		t.Fatalf("run(canceled) error = %v; want %v", err, context.Canceled)
	}
}

func TestRunWriteFailure(t *testing.T) {
	writeErr := errors.New("write failed")
	err := run(context.Background(), []string{"--help"}, failingWriter{err: writeErr})
	if !errors.Is(err, writeErr) {
		t.Fatalf("run(failingWriter) error = %v; want %v", err, writeErr)
	}
}

func TestSubcommandHelpAndLoopbackGuardAndHUDPrint(t *testing.T) {
	for _, cmd := range []string{"daemon", "status", "start", "send", "approve", "inspect", "watch", "hud"} {
		var out bytes.Buffer
		if err := run(context.Background(), []string{cmd, "--help"}, &out); err != nil {
			t.Fatalf("run(%s --help) error = %v; want nil", cmd, err)
		}
		if strings.TrimSpace(out.String()) == "" {
			t.Fatalf("run(%s --help) printed empty usage", cmd)
		}
	}

	// Non-loopback --listen must be rejected.
	var daemonOut bytes.Buffer
	if err := run(context.Background(), []string{"daemon", "--listen", "0.0.0.0:4792"}, &daemonOut); err == nil {
		t.Fatal("expected daemon --listen 0.0.0.0:4792 to be rejected")
	}

	// hud --print-only prints tokenized URL.
	tmp := t.TempDir()
	tokPath := filepath.Join(tmp, "token")
	if err := os.WriteFile(tokPath, []byte("abc123\n"), 0o600); err != nil {
		t.Fatalf("write token: %v", err)
	}
	t.Setenv("AGENT_BRIDGE_TOKEN", "")
	var hudOut bytes.Buffer
	if err := run(context.Background(), []string{"hud", "--print-only", "--token-file", tokPath}, &hudOut); err != nil {
		t.Fatalf("run(hud --print-only) error = %v", err)
	}
	if !strings.Contains(hudOut.String(), "http://127.0.0.1:4792/#token=abc123") {
		t.Fatalf("unexpected hud output: %q", hudOut.String())
	}
}
