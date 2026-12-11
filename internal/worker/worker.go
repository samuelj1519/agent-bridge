// Package worker defines declarative worker profiles (codex, grok, agy) and
// terminal screen cleaning / alert extraction utilities.
package worker

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

// ErrUnknownWorker indicates an unsupported worker agent name.
var ErrUnknownWorker = errors.New("unknown worker")

// Profile declares how to start a worker agent inside a terminal manager and
// how to map standard approval decisions to terminal key sequences.
type Profile struct {
	Name        string
	DisplayName string
	Binary      string
	BaseArgs    []string
	PromptFlag  string // If empty, initial prompt is passed as positional argument.
}

// LaunchCommand builds the argv used by a manager to launch this worker interactively.
func (p Profile) LaunchCommand(prompt string) []string {
	argv := make([]string, 0, 1+len(p.BaseArgs)+3)
	argv = append(argv, p.Binary)
	argv = append(argv, p.BaseArgs...)
	if trimmed := strings.TrimSpace(prompt); trimmed != "" {
		if p.PromptFlag != "" {
			argv = append(argv, p.PromptFlag, trimmed)
		} else {
			if strings.HasPrefix(trimmed, "-") {
				argv = append(argv, "--")
			}
			argv = append(argv, trimmed)
		}
	}
	return argv
}

// ApprovalKeys maps a high-level decision using default prompt assumptions.
// Prefer ResolveApprovalKeys with actual screen text so ambiguous prompts fail closed.
func (p Profile) ApprovalKeys(decision string) ([]string, bool) {
	return ResolveApprovalKeys(p, decision, "[y/n]")
}

var (
	numberedOptionPattern = regexp.MustCompile(`^\s*(?:[›>❯▸→]\s*)?([1-9])\.\s+(.+)$`)
	escHintPattern        = regexp.MustCompile(`(?i)(?:^|[\s·•|(\[])esc(?:\s+(?:back|cancel|skip|quit|deny|reject|close|to\s+cancel)|[·•)\]]|$)|\bpress\s+esc\b`)
	wordNoPattern         = regexp.MustCompile(`\b(?:no|deny|reject|cancel|back|quit|abort|skip)\b`)
	wordAllowOncePattern  = regexp.MustCompile(`\b(?:yes|allow|approve|trust|proceed|confirm|continue|accept)\b`)
	wordSessionPattern    = regexp.MustCompile(`\b(?:always|session|trust all|don't ask|forever)\b`)
	ynPromptPattern       = regexp.MustCompile(`(?i)(\[y/n\]|\(y/n\)|\[y/a/n\]|\(y/a/n\)|yes/no|\byes,\s*proceed\b.*\by\b)`)
)

type menuOption struct {
	num         string
	label       string
	highlighted bool
}

func isHighlightedPrefix(trimmed string) bool {
	for _, prefix := range []string{"›", ">", "❯", "▸", "→"} {
		if strings.HasPrefix(trimmed, prefix) {
			return true
		}
	}
	return false
}

// parseBottomMenuOptions extracts only the last contiguous numbered menu block
// near the bottom of the screen so earlier markdown lists never hijack approval choices.
func parseBottomMenuOptions(screen string) []menuOption {
	lines := strings.Split(screen, "\n")
	if len(lines) > 14 {
		lines = lines[len(lines)-14:]
	}
	var current, lastBlock []menuOption
	for _, line := range lines {
		m := numberedOptionPattern.FindStringSubmatch(line)
		if len(m) == 3 {
			trimmed := strings.TrimSpace(line)
			current = append(current, menuOption{
				num:         m[1],
				label:       strings.TrimSpace(m[2]),
				highlighted: isHighlightedPrefix(trimmed),
			})
			continue
		}
		if len(current) > 0 {
			lastBlock = current
			current = nil
		}
	}
	if len(current) > 0 {
		lastBlock = current
	}
	if len(lastBlock) == 0 || lastBlock[0].num != "1" {
		return nil
	}
	return lastBlock
}

// ResolveApprovalKeys maps a decision to safe terminal keystrokes using observed screen text.
// Fails closed (ok=false) whenever no explicit, unambiguous prompt match exists.
func ResolveApprovalKeys(_ Profile, decision, screen string) ([]string, bool) {
	norm := strings.ToLower(strings.TrimSpace(decision))
	if opts := parseBottomMenuOptions(screen); len(opts) > 0 {
		return resolveMenuKeys(norm, opts, screen)
	}
	tail := TailLines(screen, 6)
	if !ynPromptPattern.MatchString(tail) {
		switch norm {
		case "approve_once", "allow", "yes":
			if pressEnterContinuePattern.MatchString(tail) {
				return []string{"enter"}, true
			}
		case "deny", "reject", "no":
			if (pressEnterContinuePattern.MatchString(tail) || oauthURLPattern.MatchString(screen)) && escHintPattern.MatchString(tail) {
				return []string{"esc"}, true
			}
		}
		return nil, false
	}
	lowerTail := strings.ToLower(tail)
	switch norm {
	case "approve_once", "allow", "yes":
		return []string{"y", "enter"}, true
	case "approve_session", "allow_session", "always":
		if strings.Contains(lowerTail, "always") || strings.Contains(lowerTail, "[y/a/n]") || strings.Contains(lowerTail, "(y/a/n)") {
			return []string{"a", "enter"}, true
		}
		return nil, false
	case "deny", "reject", "no":
		return []string{"n", "enter"}, true
	default:
		return nil, false
	}
}

func resolveMenuKeys(norm string, opts []menuOption, screen string) ([]string, bool) {
	tail := strings.ToLower(TailLines(screen, 4))
	switch norm {
	case "approve_once", "allow", "yes":
		for _, opt := range opts {
			lbl := strings.ToLower(opt.label)
			if wordNoPattern.MatchString(lbl) || wordSessionPattern.MatchString(lbl) || strings.Contains(lbl, "without") {
				continue
			}
			if wordAllowOncePattern.MatchString(lbl) {
				if opt.highlighted {
					return []string{"enter"}, true
				}
				return []string{opt.num, "enter"}, true
			}
		}
		if pressEnterContinuePattern.MatchString(tail) {
			return []string{"enter"}, true
		}
		return nil, false

	case "approve_session", "allow_session", "always":
		for _, opt := range opts {
			lbl := strings.ToLower(opt.label)
			if wordNoPattern.MatchString(lbl) {
				continue
			}
			if wordSessionPattern.MatchString(lbl) {
				if opt.highlighted {
					return []string{"enter"}, true
				}
				return []string{opt.num, "enter"}, true
			}
		}
		return nil, false

	case "deny", "reject", "no":
		// Only honor "esc to cancel" when an actual approval menu or interactive prompt is visible on screen;
		// a plain running-command status bar ("esc to cancel") without prompt cues must not trigger Esc.
		if (len(opts) > 0 || pressEnterContinuePattern.MatchString(tail) || oauthURLPattern.MatchString(screen)) && escHintPattern.MatchString(tail) {
			return []string{"esc"}, true
		}
		for _, opt := range opts {
			lbl := strings.ToLower(opt.label)
			// Never treat an allow/yes option containing incidental words as a denial.
			if wordAllowOncePattern.MatchString(lbl) && !strings.Contains(lbl, "without") {
				continue
			}
			if wordNoPattern.MatchString(lbl) || strings.Contains(lbl, "without") {
				if opt.highlighted {
					return []string{"enter"}, true
				}
				return []string{opt.num, "enter"}, true
			}
		}
		return nil, false

	default:
		return nil, false
	}
}

// Lookup resolves a built-in worker profile by name.
func Lookup(name string) (Profile, error) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "codex":
		return Profile{
			Name:        "codex",
			DisplayName: "Codex CLI",
			Binary:      "codex",
		}, nil
	case "grok":
		return Profile{
			Name:        "grok",
			DisplayName: "Grok CLI",
			Binary:      "grok",
		}, nil
	case "agy", "antigravity":
		return Profile{
			Name:        "agy",
			DisplayName: "Antigravity CLI",
			Binary:      "agy",
			PromptFlag:  "-i",
		}, nil
	default:
		return Profile{}, fmt.Errorf("%w: %q (supported: codex, grok, agy)", ErrUnknownWorker, name)
	}
}

// DetectFromCommand infers the worker kind from a terminal's argv.
func DetectFromCommand(argv []string) string {
	if len(argv) == 0 {
		return "generic"
	}
	base := strings.ToLower(filepath.Base(argv[0]))
	switch {
	case base == "codex" || strings.HasPrefix(base, "codex-"):
		return "codex"
	case base == "grok" || strings.HasPrefix(base, "grok-"):
		return "grok"
	case base == "agy" || strings.Contains(base, "antigravity"):
		return "agy"
	case base == "claude":
		return "claude"
	default:
		return "generic"
	}
}

var (
	oscPattern = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	csiPattern = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	escPattern = regexp.MustCompile(`\x1b[@-Z\\-_]`)
)

// CleanScreen strips ANSI escape sequences, normalizes carriage-return overwrites,
// collapses excess blank lines, and returns at most the last maxLines non-noisy lines.
func CleanScreen(raw string, maxLines int) string {
	s := oscPattern.ReplaceAllString(raw, "")
	s = csiPattern.ReplaceAllString(s, "")
	s = escPattern.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")

	rawLines := strings.Split(s, "\n")
	cleaned := make([]string, 0, len(rawLines))
	prevBlank := false
	for _, line := range rawLines {
		line = strings.TrimRight(line, "\r")
		if idx := strings.LastIndexByte(line, '\r'); idx >= 0 {
			line = line[idx+1:]
		}
		line = strings.TrimRight(line, " \t")
		if line == "" {
			if prevBlank || len(cleaned) == 0 {
				continue
			}
			prevBlank = true
		} else {
			prevBlank = false
		}
		cleaned = append(cleaned, line)
	}
	for len(cleaned) > 0 && cleaned[len(cleaned)-1] == "" {
		cleaned = cleaned[:len(cleaned)-1]
	}
	if maxLines > 0 && len(cleaned) > maxLines {
		cleaned = cleaned[len(cleaned)-maxLines:]
	}
	return strings.Join(cleaned, "\n")
}

// TailLines returns at most the last n lines of text.
func TailLines(text string, n int) string {
	if text == "" || n <= 0 {
		return text
	}
	lines := strings.Split(text, "\n")
	if len(lines) <= n {
		return text
	}
	return strings.Join(lines[len(lines)-n:], "\n")
}

// AlertCard is a compact, LLM- and human-friendly card for special events
// (approval requests, input prompts, or failures).
type AlertCard struct {
	Kind        string   `json:"kind"`
	Category    string   `json:"category,omitempty"`
	Summary     string   `json:"summary"`
	Excerpt     string   `json:"excerpt"`
	Suggestions []string `json:"suggestions,omitempty"`
}

// ExtractAlert builds a structured alert card when a session needs attention or failed.
// Returns nil for normal working/idle/exited-0 states.
func ExtractAlert(state manager.State, cleanedScreen string, exitCode *int, nativeHint string) *AlertCard {
	switch state {
	case manager.StateNeedsApproval:
		summary := strings.TrimSpace(nativeHint)
		if summary == "" {
			summary = "worker is waiting for permission approval"
		}
		suggestions := extractMenuSuggestions(cleanedScreen)
		if len(suggestions) == 0 {
			suggestions = []string{
				"approve_once (allow once)",
				"approve_session (allow for this session)",
				"deny (reject)",
				"or attach natively if options are non-standard",
			}
		}
		return &AlertCard{
			Kind:        "approval_required",
			Summary:     summary,
			Excerpt:     TailLines(cleanedScreen, 12),
			Suggestions: suggestions,
		}
	case manager.StateNeedsInput:
		summary := strings.TrimSpace(nativeHint)
		if summary == "" {
			summary = "worker is waiting for user input"
		}
		return &AlertCard{
			Kind:        "input_required",
			Summary:     summary,
			Excerpt:     TailLines(cleanedScreen, 12),
			Suggestions: []string{"send answer via bridge_send", "or attach natively"},
		}
	case manager.StateFailed:
		return buildFailureAlert(cleanedScreen, exitCode, nativeHint)
	default:
		if exitCode != nil && *exitCode != 0 {
			return buildFailureAlert(cleanedScreen, exitCode, nativeHint)
		}
		return nil
	}
}

func extractMenuSuggestions(screen string) []string {
	opts := parseBottomMenuOptions(screen)
	if len(opts) == 0 {
		return nil
	}
	out := make([]string, 0, len(opts))
	for _, o := range opts {
		out = append(out, fmt.Sprintf("%s. %s", o.num, o.label))
	}
	return out
}

func buildFailureAlert(cleanedScreen string, exitCode *int, nativeHint string) *AlertCard {
	lower := strings.ToLower(cleanedScreen + "\n" + nativeHint)
	category := "process_crashed"
	switch {
	case strings.Contains(lower, "rate limit") || strings.Contains(lower, "429") ||
		strings.Contains(lower, "unauthorized") || strings.Contains(lower, "401") ||
		strings.Contains(lower, "api key") || strings.Contains(lower, "authentication"):
		category = "api_or_auth_error"
	case strings.Contains(lower, "connection refused") || strings.Contains(lower, "disconnected"):
		category = "manager_disconnected"
	}

	summary := strings.TrimSpace(nativeHint)
	if summary == "" {
		if exitCode != nil {
			summary = fmt.Sprintf("worker failed (exit code %d)", *exitCode)
		} else {
			summary = fmt.Sprintf("worker reported %s", category)
		}
	}
	return &AlertCard{
		Kind:     "failed",
		Category: category,
		Summary:  summary,
		Excerpt:  TailLines(cleanedScreen, 20),
		Suggestions: []string{
			"inspect more lines via bridge_inspect",
			"send a corrective instruction or restart the session",
			"or attach natively to troubleshoot",
		},
	}
}

var (
	pressEnterContinuePattern = regexp.MustCompile(`(?i)\bpress\s+enter\s+to\s+(continue|confirm)\b`)
	approvalCuePattern        = regexp.MustCompile(`(?i)(do you want|allow|approve|trust|permission|confirm|press enter to (confirm|continue))`)
	oauthURLPattern           = regexp.MustCompile(`https?://[^\s]+(?:oauth|authorize|login|device|auth)[^\s]*`)
)

// DetectInteractiveState inspects cleaned terminal output to catch interactive approval,
// trust, or login prompts when the underlying manager still reports idle/working/starting.
func DetectInteractiveState(raw string) (manager.State, *AlertCard) {
	cleaned := CleanScreen(raw, 25)
	if cleaned == "" {
		return "", nil
	}
	tail := TailLines(cleaned, 10)
	bottom := TailLines(cleaned, 6)

	// 1. OAuth / browser login flow (e.g. Codex `https://auth.openai.com/oauth/authorize?...`).
	if authURL := extractWrappedAuthURL(cleaned); authURL != "" {
		return manager.StateNeedsInput, &AlertCard{
			Kind:        "input_required",
			Category:    "auth_login",
			Summary:     "等待浏览器登录认证（可点击下方链接完成登录）",
			Excerpt:     tail,
			Suggestions: []string{authURL},
		}
	}

	// 2. Numbered approval / trust menu with explicit confirmation cue.
	opts := parseBottomMenuOptions(cleaned)
	if len(opts) >= 2 && (approvalCuePattern.MatchString(tail) || escHintPattern.MatchString(tail)) {
		return manager.StateNeedsApproval, ExtractAlert(manager.StateNeedsApproval, cleaned, nil, "")
	}

	// 3. Explicit [y/n], (y/n), [y/a/n] prompt in bottom 6 lines.
	if ynPromptPattern.MatchString(bottom) {
		return manager.StateNeedsApproval, ExtractAlert(manager.StateNeedsApproval, cleaned, nil, "")
	}

	// 4. Explicit "Press enter to continue" confirmation prompt.
	if pressEnterContinuePattern.MatchString(bottom) {
		return manager.StateNeedsApproval, &AlertCard{
			Kind:        "approval_required",
			Summary:     "等待确认继续（Press enter to continue）",
			Excerpt:     tail,
			Suggestions: []string{"approve_once (enter)", "deny (esc)"},
		}
	}

	return "", nil
}

// extractWrappedAuthURL rejoins terminal-wrapped OAuth/login URLs (where TUI hard-wraps at column width).
func extractWrappedAuthURL(cleaned string) string {
	lines := strings.Split(cleaned, "\n")
	for i, rawLine := range lines {
		line := strings.TrimSpace(rawLine)
		idx := strings.Index(line, "https://")
		if idx == -1 {
			idx = strings.Index(line, "http://")
		}
		if idx == -1 {
			continue
		}
		url := strings.Fields(line[idx:])[0]
		// Append subsequent wrapped continuation lines that have no spaces and look like URL fragments.
		for j := i + 1; j < len(lines); j++ {
			next := strings.TrimSpace(lines[j])
			if next == "" || strings.ContainsAny(next, " \t") {
				break
			}
			if strings.HasPrefix(next, "http://") || strings.HasPrefix(next, "https://") {
				break
			}
			url += next
		}
		if oauthURLPattern.MatchString(url) {
			return url
		}
	}
	return ""
}

// ExtractProgressLine returns the last meaningful single-line status snippet from raw terminal output.
func ExtractProgressLine(raw string) string {
	cleaned := CleanScreen(raw, 20)
	if cleaned == "" {
		return ""
	}
	lines := strings.Split(cleaned, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || isDecorativeOrPromptLine(line) {
			continue
		}
		runes := []rune(line)
		if len(runes) > 96 {
			return string(runes[:95]) + "…"
		}
		return line
	}
	return ""
}

func isDecorativeOrPromptLine(line string) bool {
	if line == "$" || line == "%" || line == ">" || line == "❯" || line == "▸" || line == "#" {
		return true
	}
	lower := strings.ToLower(line)
	if strings.Contains(lower, "? for shortcuts") ||
		strings.Contains(lower, "? shortcuts") ||
		strings.HasPrefix(lower, "esc to cancel") ||
		strings.HasPrefix(lower, "enter/esc latest") ||
		strings.Contains(lower, "auto · gemini") {
		return true
	}
	for _, r := range line {
		switch r {
		case '─', '━', '═', '┌', '┐', '└', '┘', '├', '┤', '┬', '┴', '┼', '│', '┃', '╭', '╮', '╯', '╰', '-', '=', '_', '*', '·', ' ', '\t':
			continue
		default:
			return false
		}
	}
	return true
}
