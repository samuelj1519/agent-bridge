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
	if got := codex.LaunchCommand("- review auth\n- add tests"); !slices.Equal(got, []string{"codex", "--", "- review auth\n- add tests"}) {
		t.Fatalf("codex leading-dash LaunchCommand = %v", got)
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
	if keys, ok := ResolveApprovalKeys(codex, "approve_session", trustScreen); ok {
		t.Fatalf("trust approve_session should be rejected, got %v", keys)
	}

	// Regression: "now" / "node" in an allow option must NEVER be matched as "no" on deny!
	nodeScreen := "  Run node script?\n› 1. Yes, allow node command now\n  2. Deny\n  description: runs tests"
	if keys, ok := ResolveApprovalKeys(codex, "deny", nodeScreen); !ok || !slices.Equal(keys, []string{"2", "enter"}) {
		t.Fatalf("node deny = %v, %v; want [2 enter], true (must not match 'node'/'now' or 'description')", keys, ok)
	}

	hooksScreen := "  Hooks need review\n› 1. Review hooks\n  2. Trust all and continue\n  3. Continue without trusting\n  enter confirm · esc skip"
	if keys, ok := ResolveApprovalKeys(codex, "approve_session", hooksScreen); !ok || !slices.Equal(keys, []string{"2", "enter"}) {
		t.Fatalf("hooks approve_session = %v, %v; want [2 enter], true", keys, ok)
	}
	// Option 1 is "Review hooks" (not an allow_once option) — must fail closed.
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", hooksScreen); ok {
		t.Fatalf("hooks approve_once should fail closed, got %v", keys)
	}

	ynScreen := "Allow command `go test`? [y/n]"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", ynScreen); !ok || !slices.Equal(keys, []string{"y", "enter"}) {
		t.Fatalf("yn approve_once = %v, %v; want [y enter], true", keys, ok)
	}
	grokScreen := "Do you trust the contents of this directory?\nYes, proceed    y\nNo, quit    n"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", grokScreen); !ok || !slices.Equal(keys, []string{"y", "enter"}) {
		t.Fatalf("grok approve_once = %v, %v; want [y enter], true", keys, ok)
	}

	// Unrecognized free-form screen must fail closed rather than sending blind y/n.
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", "Press F12 to confirm deployment"); ok {
		t.Fatalf("unrecognized screen should fail closed, got %v", keys)
	}

	// Regression: [y/a/n] must support approve_session, and U+276F cursor + ./esc-check.sh path must map cleanly.
	yanScreen := "Allow bash tool for this session? [y/a/n]"
	if keys, ok := ResolveApprovalKeys(codex, "approve_session", yanScreen); !ok || !slices.Equal(keys, []string{"a", "enter"}) {
		t.Fatalf("[y/a/n] approve_session = %v, %v; want [a enter], true", keys, ok)
	}
	heavyArrowScreen := "Run ./esc-check.sh?\n❯ 1. Allow once\n  2. Deny\n  file: ./esc-check.sh"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", heavyArrowScreen); !ok || !slices.Equal(keys, []string{"enter"}) {
		t.Fatalf("U+276F approve_once = %v, %v; want [enter], true", keys, ok)
	}
	if keys, ok := ResolveApprovalKeys(codex, "deny", heavyArrowScreen); !ok || !slices.Equal(keys, []string{"2", "enter"}) {
		t.Fatalf("deny with ./esc-check.sh = %v, %v; want [2 enter], true", keys, ok)
	}
	// Earlier [y/n] buried above the bottom 6 lines must not trigger blind y/n.
	buriedYN := "old log [y/n]\nline 2\nline 3\nline 4\nline 5\nline 6\nPress F12 to continue"
	if keys, ok := ResolveApprovalKeys(codex, "approve_once", buriedYN); ok {
		t.Fatalf("buried [y/n] should fail closed, got %v", keys)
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
	// Regression: trailing standalone \r without \n must not wipe the prompt line.
	if got := CleanScreen("Allow running tests? [y/n]\r", 5); got != "Allow running tests? [y/n]" {
		t.Fatalf("CleanScreen(trailing CR) = %q; want prompt preserved", got)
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

func TestExtractProgressLine(t *testing.T) {
	raw := "\x1b[32mRunning go test -race ./internal/...\x1b[0m\n──────────────\n❯\n"
	got := ExtractProgressLine(raw)
	if got != "Running go test -race ./internal/..." {
		t.Fatalf("ExtractProgressLine() = %q; want meaningful status line", got)
	}
	if empty := ExtractProgressLine("──────\n$\n"); empty != "" {
		t.Fatalf("ExtractProgressLine(decorative) = %q; want empty", empty)
	}
	// Regression: running-command footer "esc to cancel" with NO approval menu must NOT match deny.
	runningScreen := "Running go test ./...\n──────────────\nesc to cancel    auto · Gemini 4 Neon"
	if keys, ok := ResolveApprovalKeys(Profile{Name: "agy"}, "deny", runningScreen); ok {
		t.Fatalf("ResolveApprovalKeys(deny on running footer) = %v, true; want false", keys)
	}
}

func TestDetectInteractiveState(t *testing.T) {
	// 1. Codex OAuth wrapped URL screen.
	oauthScreen := "  If the link doesn't open automatically, press c to copy it:\n\n" +
		"  https://auth.openai.com/oauth/authorize?response_type=code&client_id=abc\n" +
		"  &state=xyz123\n\n" +
		"  Press esc to cancel"
	st, card := DetectInteractiveState(oauthScreen)
	if st != manager.StateNeedsInput || card == nil || card.Category != "auth_login" {
		t.Fatalf("DetectInteractiveState(oauth) = %q, %+v; want needs_input/auth_login", st, card)
	}
	if len(card.Suggestions) != 1 || card.Suggestions[0] != "https://auth.openai.com/oauth/authorize?response_type=code&client_id=abc&state=xyz123" {
		t.Fatalf("rejoined oauth URL = %+v", card.Suggestions)
	}

	// 2. Codex numbered trust prompt when manager still reports idle.
	trustScreen := "  Trust this folder?\n› 1. Yes, continue\n  2. No, quit\n  Press enter to continue"
	st, card = DetectInteractiveState(trustScreen)
	if st != manager.StateNeedsApproval || card == nil {
		t.Fatalf("DetectInteractiveState(trust) = %q, %+v; want needs_approval", st, card)
	}

	// 3. Normal idle TUI screen must NOT false-positive.
	idleScreen := "  All tests passed.\n──────────────\n>\n? for shortcuts    auto · Gemini 4 Neon"
	if st, card := DetectInteractiveState(idleScreen); st != "" || card != nil {
		t.Fatalf("DetectInteractiveState(idle) = %q, %+v; want empty", st, card)
	}
}

func TestCleanScreenAndSanitizeANSI(t *testing.T) {
	// 1. Colon-SGR (ITU T.416), Kitty keyboard CSI, DCS/APC/OSC must all be stripped in CleanScreen.
	raw := "\x1b]0;title\x07\x1bP1+q544e\x1b\\\x1b[>1u\x1b[38:2::255:128:0morange\x1b[4:3munder\x1b[0m\n\x1b[32m+ added line\x1b[0m"
	cleaned := CleanScreen(raw, 20)
	if cleaned != "orangeunder\n+ added line" {
		t.Fatalf("CleanScreen(colon/dcs/osc) = %q; want %q", cleaned, "orangeunder\n+ added line")
	}

	// 2. SanitizeANSI keeps SGR (both semicolon and colon), strips OSC/DCS/non-SGR CSI/BEL/NUL.
	san := SanitizeANSI(raw+"\x1b[2J\x1b[10;5H\x00", 20)
	if !strings.Contains(san, "\x1b[38:2::255:128:0m") || !strings.Contains(san, "\x1b[32m+ added line\x1b[0m") {
		t.Fatalf("SanitizeANSI dropped valid SGR: %q", san)
	}
	if strings.Contains(san, "\x1b]0;") || strings.Contains(san, "\x1bP") || strings.Contains(san, "\x1b[2J") || strings.Contains(san, "\x00") {
		t.Fatalf("SanitizeANSI kept unsafe escape/control bytes: %q", san)
	}
	// Stripping SGR from SanitizeANSI must match CleanScreen identically (approval hash parity).
	if CleanScreen(san, 20) != cleaned {
		t.Fatalf("CleanScreen(SanitizeANSI) = %q; want %q", CleanScreen(san, 20), cleaned)
	}

	// 3. SGR opened on earlier sliced lines or before \r on any line must be carried forward cleanly.
	multi := "\x1b[31mheader\nstill red\nold\rnew red"
	sliced := SanitizeANSI(multi, 2)
	if !strings.HasPrefix(sliced, "\x1b[31mstill red\n") || !strings.Contains(sliced, "new red") || strings.Contains(sliced, "old") {
		t.Fatalf("SanitizeANSI(slice+cr) = %q", sliced)
	}
	crSecondLine := "hello\n\x1b[31mold\rnew"
	gotCR := SanitizeANSI(crSecondLine, 5)
	if gotCR != "hello\n\x1b[31mnew" {
		t.Fatalf("SanitizeANSI(cr on line > 0) = %q; want %q", gotCR, "hello\n\x1b[31mnew")
	}

	// 4. UTF-8 rune and SGR boundary safe truncation on >4KiB line.
	longLine := "\x1b[32m" + strings.Repeat("中", 2000) + "\x1b[0m"
	cut := SanitizeANSI(longLine, 5)
	if len(cut) > maxANSILineBytes+len("\x1b[0m") || !strings.HasSuffix(cut, "\x1b[0m") {
		t.Fatalf("SanitizeANSI(longLine) len=%d suffix=%q", len(cut), cut[max(0, len(cut)-8):])
	}
	// Ensure valid UTF-8 after truncation.
	for i, r := range cut {
		if r == '\ufffd' {
			t.Fatalf("invalid UTF-8 rune at byte %d after truncation", i)
		}
	}
}
