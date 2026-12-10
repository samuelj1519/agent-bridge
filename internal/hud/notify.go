package hud

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
)

// NotifyFunc delivers a local OS alert for an attention-worthy worker transition.
type NotifyFunc func(ctx context.Context, title, subtitle, message string) error

// StartNotifier watches hub signals and sends debounced, non-blocking OS notifications
// when a session enters needs_approval, needs_input, or failed.
func StartNotifier(ctx context.Context, hub *mcpserver.Hub, send NotifyFunc) {
	if send == nil {
		send = DefaultNotify
	}
	ch, unsub := hub.SubscribeSignals()
	go func() {
		defer unsub()
		var (
			mu       sync.Mutex
			lastSent = make(map[string]time.Time)
		)
		for {
			select {
			case <-ctx.Done():
				return
			case sig := <-ch:
				subtitle, body, shouldNotify := formatNotification(sig)
				if !shouldNotify {
					continue
				}
				key := sig.SessionID + ":" + string(sig.State)
				mu.Lock()
				prev := lastSent[key]
				if time.Since(prev) < 8*time.Second {
					mu.Unlock()
					continue
				}
				lastSent[key] = time.Now()
				mu.Unlock()
				// Dispatch asynchronously so osascript latency never blocks signal consumption.
				go func(sub, msg string) {
					_ = send(ctx, "Agent Bridge", sub, msg)
				}(subtitle, body)
			}
		}
	}()
}

func formatNotification(sig mcpserver.Signal) (subtitle, body string, ok bool) {
	detail := strings.TrimSpace(sig.Detail)
	switch sig.State {
	case manager.StateNeedsApproval:
		if detail == "" {
			detail = "Worker is waiting for permission approval."
		}
		return fmt.Sprintf("Approval needed (%s)", sig.SessionID), detail, true
	case manager.StateNeedsInput:
		if detail == "" {
			detail = "Worker is waiting for your input."
		}
		return fmt.Sprintf("Input needed (%s)", sig.SessionID), detail, true
	case manager.StateFailed:
		if detail == "" {
			detail = "Worker exited with an error."
		}
		return fmt.Sprintf("Worker failed (%s)", sig.SessionID), detail, true
	default:
		return "", "", false
	}
}

const appleScriptNotify = `on run argv
display notification (item 1 of argv) with title (item 2 of argv) subtitle (item 3 of argv)
end run`

// DefaultNotify fires a native macOS notification via osascript argv passing (injection-safe);
// no-op on non-macOS systems.
func DefaultNotify(ctx context.Context, title, subtitle, message string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return exec.CommandContext(
		callCtx,
		"osascript",
		"-e", appleScriptNotify,
		"--",
		sanitizeNotificationText(message),
		sanitizeNotificationText(title),
		sanitizeNotificationText(subtitle),
	).Run()
}

func sanitizeNotificationText(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	runes := []rune(strings.TrimSpace(s))
	if len(runes) > 160 {
		return string(runes[:160]) + "..."
	}
	return string(runes)
}
