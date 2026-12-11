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

	"github.com/samuelj1519/agent-bridge/internal/hud"
	"github.com/samuelj1519/agent-bridge/internal/manager/herdr"
	"github.com/samuelj1519/agent-bridge/internal/manager/herdrcore"
	"github.com/samuelj1519/agent-bridge/internal/manager/rex"
	"github.com/samuelj1519/agent-bridge/internal/mcpserver"
	"github.com/samuelj1519/agent-bridge/internal/store"
)

// ErrUnknownCommand indicates an unsupported top-level subcommand.
var ErrUnknownCommand = errors.New("unknown command")

const usageText = `agent-bridge - personal AI fleet control hub

Usage:
  agent-bridge <command> [options]

Commands:
  daemon    Run the local bridge daemon (Streamable HTTP MCP server)
  status    Show active tasks, worker sessions, and pending alerts
  start     Start a worker agent session via a local manager
  send      Send a follow-up prompt to a running worker session
  approve   Respond to a pending approval prompt (guarded by screen hash)
  inspect   Inspect cleaned recent output for a session (or save handoff / stop / archive task)
  watch     Wait for real-time state, approval, or failure events
  hud       Open the local Web HUD in your browser with the local token pre-filled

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
	case "hud":
		return runOpenHUD(ctx, args[1:], stdout)
	case "status", "start", "send", "approve", "inspect", "watch":
		return runClientTool(ctx, args[0], args[1:], stdout)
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
	fs.SetOutput(stdout)
	listenAddr := fs.String("listen", "127.0.0.1:4792", "loopback HTTP address")
	dbPath := fs.String("db", filepath.Join(defaultDir, "bridge.sqlite"), "SQLite WAL database path")
	tokenPath := fs.String("token-file", filepath.Join(defaultDir, "token"), "path to 0600 bearer token file")
	hcSocket := fs.String("hc-socket", "", "optional explicit herdr-core Unix socket path")
	herdrSocket := fs.String("herdr-socket", "", "optional explicit herdr TUI Unix socket path")
	noNotify := fs.Bool("no-notify", false, "disable native OS alert notifications")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return fmt.Errorf("parse daemon flags: %w", err)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	if !isLoopbackListenAddr(*listenAddr) {
		return fmt.Errorf("refusing non-loopback listen address %q (use 127.0.0.1, localhost, or [::1])", *listenAddr)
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
	if sock := strings.TrimSpace(*hcSocket); sock != "" {
		hcAdapter.SocketPaths = []string{sock}
		if eps, dErr := hcAdapter.Discover(ctx); dErr != nil || len(eps) == 0 {
			_, _ = fmt.Fprintf(stdout, "warning: explicit --hc-socket %q is not reachable yet (will retry)\n", sock)
		}
	}
	herdrAdapter := &herdr.Adapter{}
	if sock := strings.TrimSpace(*herdrSocket); sock != "" {
		herdrAdapter.SocketPaths = []string{sock}
		if eps, dErr := herdrAdapter.Discover(ctx); dErr != nil || len(eps) == 0 {
			_, _ = fmt.Fprintf(stdout, "warning: explicit --herdr-socket %q is not reachable yet (will retry)\n", sock)
		}
	}
	rexAdapter := &rex.Adapter{}

	hub := mcpserver.NewHub(st, hcAdapter, herdrAdapter, rexAdapter)
	subscribed := hub.StartSubscriptions(ctx)

	mux := http.NewServeMux()
	mcpserver.Mount(mux, hub, buildVersion(), token)
	hud.Mount(mux, hub, token)

	srv := &http.Server{
		Addr:              *listenAddr,
		Handler:           mcpserver.LocalhostGuard(mux),
		BaseContext:       func(net.Listener) context.Context { return ctx },
		ReadHeaderTimeout: 10 * time.Second,
	}

	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", *listenAddr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *listenAddr, err)
	}
	hudBaseURL := "http://" + ln.Addr().String() + "/"
	if !*noNotify {
		hud.StartNotifier(ctx, hub, func(notifyCtx context.Context, title, subtitle, message string) error {
			return hud.NotifyWithURL(notifyCtx, hudBaseURL, title, subtitle, message)
		})
	}
	_, _ = fmt.Fprintf(stdout, "agent-bridge daemon listening on http://%s/mcp\n", ln.Addr().String())
	_, _ = fmt.Fprintf(stdout, "web HUD: http://%s/\n", ln.Addr().String())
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
			_ = os.Chmod(path, 0o600)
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
	if err := os.Chmod(path, 0o600); err != nil {
		return "", fmt.Errorf("chmod token file: %w", err)
	}
	return token, nil
}

func isLoopbackListenAddr(addr string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		return false
	}
	host = strings.Trim(strings.ToLower(host), "[]")
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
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
