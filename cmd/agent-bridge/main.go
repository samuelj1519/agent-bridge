// Command agent-bridge runs the local daemon, MCP server, and thin CLI.
package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager/herdrcore"
	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
	"github.com/samuelj1519/agent-bridge/internal/store"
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
  daemon    Run the local bridge daemon (Streamable HTTP MCP server)
  status    Show active tasks, worker sessions, and pending alerts (M1 CLI)
  start     Start a worker agent session via a local manager (M1 CLI)
  send      Send a follow-up prompt to a running worker session (M1 CLI)
  approve   Respond to a pending approval prompt (M1 CLI)
  inspect   Inspect cleaned recent output for a session (M1 CLI)
  watch     Wait for real-time state, approval, or failure events (M1 CLI)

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
	case "daemon":
		return runDaemon(ctx, args[1:], stdout)
	case "status", "start", "send", "approve", "inspect", "watch":
		return fmt.Errorf("%s: %w (use MCP endpoint from 'agent-bridge daemon'; thin CLI lands in M1)", args[0], ErrNotImplemented)
	default:
		return fmt.Errorf("%w: %q (run 'agent-bridge --help')", ErrUnknownCommand, args[0])
	}
}

func runDaemon(ctx context.Context, args []string, stdout io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	defaultDir := filepath.Join(home, ".agent-bridge")

	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	listenAddr := fs.String("listen", "127.0.0.1:4792", "loopback HTTP address")
	dbPath := fs.String("db", filepath.Join(defaultDir, "bridge.sqlite"), "SQLite WAL database path")
	tokenPath := fs.String("token-file", filepath.Join(defaultDir, "token"), "path to 0600 bearer token file")
	hcSocket := fs.String("hc-socket", "", "optional explicit herdr-core Unix socket path")
	if err := fs.Parse(args); err != nil {
		return fmt.Errorf("parse daemon flags: %w", err)
	}

	token, err := loadOrCreateToken(*tokenPath)
	if err != nil {
		return err
	}
	st, err := store.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()

	hcAdapter := &herdrcore.Adapter{}
	if strings.TrimSpace(*hcSocket) != "" {
		hcAdapter.SocketPaths = []string{strings.TrimSpace(*hcSocket)}
	}
	hub := mcpserver.NewHub(st, hcAdapter)
	subscribed := hub.StartSubscriptions(ctx)

	handler := mcpserver.NewHTTPHandler(hub, buildVersion(), token)
	srv := &http.Server{
		Addr:              *listenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", *listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *listenAddr, err)
	}
	_, _ = fmt.Fprintf(stdout, "agent-bridge daemon listening on http://%s/mcp\n", ln.Addr().String())
	_, _ = fmt.Fprintf(stdout, "token file: %s\n", *tokenPath)
	_, _ = fmt.Fprintf(stdout, "discovered managers: %d\n", subscribed)

	errCh := make(chan error, 1)
	go func() {
		if serveErr := srv.Serve(ln); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutCtx)
	case serveErr := <-errCh:
		return serveErr
	}
}

func loadOrCreateToken(path string) (string, error) {
	if data, err := os.ReadFile(path); err == nil {
		if token := strings.TrimSpace(string(data)); token != "" {
			return token, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("read token file: %w", err)
	}

	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", fmt.Errorf("create token directory: %w", err)
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	token := hex.EncodeToString(raw[:])
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		return "", fmt.Errorf("write token file: %w", err)
	}
	return token, nil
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
