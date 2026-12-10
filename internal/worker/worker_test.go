package worker

import (
	"errors"
	"slices"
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

	grok, err := Lookup("grok")
	if err != nil {
		t.Fatalf("Lookup(grok): %v", err)
	}
	if got := strings.Join(grok.LaunchCommand("audit"), " "); got != "grok audit" {
		t.Fatalf("grok LaunchCommand = %q", got)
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

func TestResolveApprovalKeys(t *testing.T) {
	codex, _ := Lookup("codex")
	trustScreen := "  Trust this folder?\n› 1. Trust and continue\n  2. Back\n  enter continue · esc back"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", trustScreen); !ok || !slices.Equal(keys, []string{"enter"}) {
		t.Fatalf("trust approve_once = %v, %v; want [enter], true", keys, ok)
	}
	if keys, ok := ResolveApprovalKeys(codex, "deny", trustScreen); !ok || !slices.Equal(keys, []string{"esc"}) {
		t.Fatalf("trust deny = %v, %v; want [esc], true", keys, ok)
	}
	// Ambiguous approve_session must refuse to guess option 2 ("Back").
	if keys, ok := ResolveApprovalKeys(codex, "approve_session", trustScreen); ok {
		t.Fatalf("trust approve_session should be rejected, got %v", keys)
	}

	hooksScreen := "  Hooks need review\n› 1. Review hooks\n  2. Trust all and continue\n  3. Continue without trusting\n  enter confirm · esc skip"
	if keys, ok := ResolveApprovalKeys(codex, "approve_session", hooksScreen); !ok || !slices.Equal(keys, []string{"2", "enter"}) {
		t.Fatalf("hooks approve_session = %v, %v; want [2 enter], true", keys, ok)
	}

	ynScreen := "Allow command `go test`? [y/n]"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", ynScreen); !ok || !slices.Equal(keys, []string{"y", "enter"}) {
		t.Fatalf("yn approve_once = %v, %v; want [y enter], true", keys, ok)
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
	codexMenu := "  Trust this folder?\n› 1. Trust and continue\n  2. Back"
	approval := ExtractAlert(manager.StateNeedsApproval, codexMenu, nil, "startup/trust")
	if approval == nil || approval.Kind != "approval_required" || len(approval.Suggestions) != 2 {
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
