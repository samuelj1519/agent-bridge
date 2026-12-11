package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestCheckMode(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
		ok   bool
	}{
		{nil, "check", true},
		{[]string{"fmt"}, "fmt", true},
		{[]string{"vuln"}, "vuln", true},
		{[]string{"full"}, "full", true},
		{[]string{"unknown"}, "", false},
		{[]string{"vuln", "extra"}, "", false},
	} {
		got, err := checkMode(tc.args)
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("checkMode(%v) = %q, %v; want %q, ok=%v", tc.args, got, err, tc.want, tc.ok)
		}
	}
}

func TestResolveTool(t *testing.T) {
	t.Run("env override", func(t *testing.T) {
		t.Setenv("TEST_TOOL_BIN", "/custom/bin/tool")
		name, args := resolveTool("TEST_TOOL_BIN", "example.com/tool@v1.0.0", "run")
		if name != "/custom/bin/tool" || !slices.Equal(args, []string{"run"}) {
			t.Fatalf("resolveTool() = %q, %v; want /custom/bin/tool, [run]", name, args)
		}
	})

	t.Run("default pinned go run", func(t *testing.T) {
		t.Setenv("TEST_TOOL_BIN", "")
		name, args := resolveTool("TEST_TOOL_BIN", "example.com/tool@v1.0.0", "run")
		wantArgs := []string{"run", "example.com/tool@v1.0.0", "run"}
		if name != "go" || !slices.Equal(args, wantArgs) {
			t.Fatalf("resolveTool() = %q, %v; want go, %v", name, args, wantArgs)
		}
	})
}

func TestFormattingIncludesBuildVariants(t *testing.T) {
	for _, tc := range []struct{ name, source string }{
		{"cgo", "package example\n\nimport \"C\"\n\nfunc   Cgo() {}\n"},
		{"ignored", "//go:build freebsd\n\npackage example\n\nfunc   Ignored() {}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			t.Chdir(root)
			t.Setenv("GOWORK", "off")
			writeCheckFile(t, root, "go.mod", "module example.com/format\n\ngo 1.27.4\n")
			writeCheckFile(t, root, "active.go", "package example\n")
			writeCheckFile(t, root, ".worktrees/wip/ignored_wip.go", "package wip\n\nfunc   Unformatted() {}\n")
			writeCheckFile(t, root, tc.name+".go", tc.source)
			err := checkFormat()
			if err == nil || !strings.Contains(err.Error(), "unformatted Go files") {
				t.Fatalf("checkFormat() error = %v, want unformatted diagnostic", err)
			}
			if strings.Contains(err.Error(), ".worktrees") {
				t.Fatalf("checkFormat() scanned ignored .worktrees directory: %v", err)
			}
			if err := check([]string{"fmt"}); err != nil {
				t.Fatalf("check(fmt) error = %v", err)
			}
			if err := checkFormat(); err != nil {
				t.Fatalf("checkFormat() after fmt error = %v", err)
			}
			wipData, err := os.ReadFile(filepath.Join(root, ".worktrees/wip/ignored_wip.go"))
			if err != nil {
				t.Fatal(err)
			}
			if string(wipData) != "package wip\n\nfunc   Unformatted() {}\n" {
				t.Fatalf("check(fmt) modified ignored .worktrees file: %q", wipData)
			}
		})
	}
}

func TestGoFilesSkipsNodeModules(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	writeCheckFile(t, root, "main.go", "package main\n")
	writeCheckFile(t, root, "plugins/dsh-agent-bridge/node_modules/pkg/unformatted.go", "package pkg\n\nfunc   Bad() {}\n")

	paths, err := goFiles()
	if err != nil {
		t.Fatalf("goFiles() error = %v", err)
	}
	if !slices.Equal(paths, []string{"main.go"}) {
		t.Fatalf("goFiles() = %v, want [main.go]", paths)
	}
}

func writeCheckFile(t *testing.T, root, name, data string) {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}
