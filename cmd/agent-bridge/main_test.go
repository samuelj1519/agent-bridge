package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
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

func TestRunSubcommands(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		wantErr error
	}{
		{"status stub", []string{"status"}, ErrNotImplemented},
		{"unknown command", []string{"bogus"}, ErrUnknownCommand},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout bytes.Buffer
			err := run(context.Background(), tc.args, &stdout)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("run(%v) error = %v; want %v", tc.args, err, tc.wantErr)
			}
		})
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
		"--hc-socket", filepath.Join(tmp, "nonexistent.sock"),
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
