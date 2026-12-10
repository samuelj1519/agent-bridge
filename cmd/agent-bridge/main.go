// Command agent-bridge runs the local daemon, MCP server, and thin CLI.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
)

var (
	// ErrUnknownCommand indicates an unsupported top-level subcommand.
	ErrUnknownCommand = errors.New("unknown command")
	// ErrNotImplemented indicates a planned subcommand awaiting its milestone implementation.
	ErrNotImplemented = errors.New("command not implemented yet")
)

const usageText = `agent-bridge - personal AI fleet control hub

Usage:
  agent-bridge <command> [options]

Commands:
  daemon    Run the local bridge daemon (Streamable HTTP MCP + Web HUD)
  status    Show active tasks, worker sessions, and pending alerts
  start     Start a worker agent session via a local manager
  send      Send a follow-up prompt to a running worker session
  approve   Respond to a pending approval prompt (guarded by screen hash)
  inspect   Inspect cleaned recent output or failure details for a session
  watch     Wait for real-time state, approval, or failure events

Flags:
  -h, --help      Show this help message
  -V, --version   Print build version
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout io.Writer) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(stdout, usageText)
		return err
	}
	if len(args) == 1 && (args[0] == "-V" || args[0] == "--version") {
		_, err := fmt.Fprintln(stdout, buildVersion())
		return err
	}

	switch args[0] {
	case "daemon", "status", "start", "send", "approve", "inspect", "watch":
		return fmt.Errorf("%s: %w (see docs/plan.md)", args[0], ErrNotImplemented)
	default:
		return fmt.Errorf("%w: %q (run 'agent-bridge --help')", ErrUnknownCommand, args[0])
	}
}

func buildVersion() string {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return "dev"
	}
	if info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	for _, setting := range info.Settings {
		if setting.Key == "vcs.revision" && setting.Value != "" {
			return setting.Value
		}
	}
	return "dev"
}
