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

// StartNotifier watches hub signals and sends debounced OS notifications when a
// session enters needs_approval, needs_input, or failed.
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
				_ = send(ctx, "Agent Bridge", subtitle, body)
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

// DefaultNotify fires a native macOS notification via osascript; no-op on other OSes.
func DefaultNotify(ctx context.Context, title, subtitle, message string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	script := fmt.Sprintf(
		"display notification %q with title %q subtitle %q",
		sanitizeAppleScript(message),
		sanitizeAppleScript(title),
		sanitizeAppleScript(subtitle),
	)
	callCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	return exec.CommandContext(callCtx, "osascript", "-e", script).Run()
}

func sanitizeAppleScript(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) > 180 {
		return s[:180] + "..."
	}
	return s
}
