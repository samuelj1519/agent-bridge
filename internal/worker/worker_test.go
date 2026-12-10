package worker

import (
	"errors"
	"strings"
	"testing"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

func TestLookupAndLaunchCommand(t *testing.T) {
	codex, err := Lookup("codex")
	if err != nil {
		t.Fatalf("Lookup(codex): %v", err)
	}
	if got := strings.Join(codex.LaunchCommand("fix bug"), " "); got != "codex fix bug" {
		t.Fatalf("codex LaunchCommand = %q", got)
	}

	agy, err := Lookup("agy")
	if err != nil {
		t.Fatalf("Lookup(agy): %v", err)
	}
	if got := strings.Join(agy.LaunchCommand("audit"), " "); got != "agy -i audit" {
		t.Fatalf("agy LaunchCommand = %q", got)
	}

	if _, err := Lookup("unknown-agent"); !errors.Is(err, ErrUnknownWorker) {
		t.Fatalf("Lookup(unknown) err = %v; want ErrUnknownWorker", err)
	}
}

func TestCleanScreen(t *testing.T) {
	raw := "\x1b]7501;state=working\x07\x1b[32mRunning tests...\x1b[0m\r\n" +
		"progress 10%\rprogress 100%\r\n\r\n\r\n" +
		"PASS\r\n"
	got := CleanScreen(raw, 10)
	want := "Running tests...\nprogress 100%\n\nPASS"
	if got != want {
		t.Fatalf("CleanScreen() =\n%q\nwant:\n%q", got, want)
	}

	trimmed := CleanScreen("l1\nl2\nl3\nl4", 2)
	if trimmed != "l3\nl4" {
		t.Fatalf("CleanScreen(maxLines=2) = %q; want l3\\nl4", trimmed)
	}
}

func TestExtractAlert(t *testing.T) {
	approval := ExtractAlert(manager.StateNeedsApproval, "Run `go test ./...`?\n[y/n]", nil, "Run go test")
	if approval == nil || approval.Kind != "approval_required" || approval.Summary != "Run go test" {
		t.Fatalf("unexpected approval alert: %+v", approval)
	}

	code := 1
	failed := ExtractAlert(manager.StateFailed, "Error: HTTP 429 rate limit exceeded", &code, "")
	if failed == nil || failed.Kind != "failed" || failed.Category != "api_or_auth_error" {
		t.Fatalf("unexpected failed alert: %+v", failed)
	}

	if ok := ExtractAlert(manager.StateWorking, "thinking...", nil, ""); ok != nil {
		t.Fatalf("expected nil alert for working state, got %+v", ok)
	}
}
