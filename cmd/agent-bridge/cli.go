package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	defaultMCPURL = "http://127.0.0.1:4792/mcp"
	defaultHUDURL = "http://127.0.0.1:4792/"
)

type clientFlags struct {
	url       string
	tokenFile string
}

func bindClientFlags(fs *flag.FlagSet, cfg *clientFlags) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	fs.StringVar(&cfg.url, "url", defaultMCPURL, "daemon Streamable HTTP MCP URL")
	fs.StringVar(&cfg.tokenFile, "token-file", filepath.Join(home, ".agent-bridge", "token"), "path to bearer token file")
	return nil
}

func runClientTool(ctx context.Context, cmd string, args []string, stdout io.Writer) error {
	var (
		toolName string
		toolArgs map[string]any
		cfg      clientFlags
	)
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(stdout)
	if err := bindClientFlags(fs, &cfg); err != nil {
		return err
	}
	parseFlags := func() (bool, error) {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return true, nil
			}
			return false, err
		}
		if fs.NArg() > 0 {
			return false, fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
		}
		return false, nil
	}

	switch cmd {
	case "status":
		taskID := fs.String("task", "", "filter by task ID")
		onlyAlerts := fs.Bool("alerts", false, "show only sessions needing attention")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		toolName = "bridge_status"
		toolArgs = map[string]any{}
		if *taskID != "" {
			toolArgs["task_id"] = *taskID
		}
		if *onlyAlerts {
			toolArgs["only_alerts"] = true
		}

	case "start":
		workerKind := fs.String("worker", "", "worker agent: codex, grok, or agy")
		cwd := fs.String("cwd", "", "workspace directory (default: current directory)")
		prompt := fs.String("prompt", "", "initial task instruction")
		taskID := fs.String("task", "", "optional existing task ID")
		title := fs.String("title", "", "optional task/session title")
		mgr := fs.String("manager", "", "optional manager kind")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		dir := strings.TrimSpace(*cwd)
		if dir == "" {
			var err error
			dir, err = os.Getwd()
			if err != nil {
				return fmt.Errorf("get working directory: %w", err)
			}
		}
		toolName = "bridge_start"
		toolArgs = map[string]any{
			"worker":     strings.TrimSpace(*workerKind),
			"cwd":        dir,
			"prompt":     strings.TrimSpace(*prompt),
			"user_agent": "cli",
		}
		if *taskID != "" {
			toolArgs["task_id"] = *taskID
		}
		if *title != "" {
			toolArgs["title"] = *title
		}
		if *mgr != "" {
			toolArgs["manager"] = *mgr
		}

	case "send":
		sessionID := fs.String("session", "", "target Bridge session ID")
		text := fs.String("text", "", "instruction or reply text")
		idemKey := fs.String("key", "", "optional idempotency key")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		toolName = "bridge_send"
		toolArgs = map[string]any{
			"session_id": strings.TrimSpace(*sessionID),
			"text":       strings.TrimSpace(*text),
		}
		if *idemKey != "" {
			toolArgs["idempotency_key"] = *idemKey
		}

	case "approve":
		sessionID := fs.String("session", "", "target Bridge session ID")
		decision := fs.String("decision", "", "approve_once, approve_session, deny, or custom_keys")
		hash := fs.String("hash", "", "expected screen_hash")
		keysCSV := fs.String("keys", "", "comma-separated keys when decision is custom_keys")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		toolName = "bridge_approve"
		toolArgs = map[string]any{
			"session_id":           strings.TrimSpace(*sessionID),
			"decision":             strings.TrimSpace(*decision),
			"expected_screen_hash": strings.TrimSpace(*hash),
		}
		if strings.TrimSpace(*keysCSV) != "" {
			parts := strings.Split(*keysCSV, ",")
			keys := make([]string, 0, len(parts))
			for _, p := range parts {
				if k := strings.TrimSpace(p); k != "" {
					keys = append(keys, k)
				}
			}
			toolArgs["custom_keys"] = keys
		}

	case "inspect":
		sessionID := fs.String("session", "", "target Bridge session ID")
		lines := fs.Int("lines", 40, "cleaned tail lines")
		handoff := fs.String("handoff", "", "optional task handoff note")
		taskStatus := fs.String("task-status", "", "optional task status update (active, paused, done)")
		stop := fs.Bool("stop", false, "interrupt running session")
		force := fs.Bool("force", false, "force-kill when --stop is set")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		toolName = "bridge_inspect"
		toolArgs = map[string]any{
			"session_id": strings.TrimSpace(*sessionID),
			"lines":      *lines,
		}
		if *handoff != "" {
			toolArgs["handoff_note"] = *handoff
			toolArgs["user_agent"] = "cli"
		}
		if strings.TrimSpace(*taskStatus) != "" {
			toolArgs["task_status"] = strings.TrimSpace(*taskStatus)
		}
		if *stop {
			toolArgs["stop"] = true
		}
		if *force {
			toolArgs["force_kill"] = true
		}

	case "watch":
		sessionID := fs.String("session", "", "optional Bridge session ID")
		taskID := fs.String("task", "", "optional task ID")
		timeoutSec := fs.Int("timeout", 30, "wait timeout in seconds (max 120)")
		if help, err := parseFlags(); err != nil || help {
			return err
		}
		toolName = "bridge_watch"
		toolArgs = map[string]any{
			"timeout_sec": *timeoutSec,
		}
		if *sessionID != "" {
			toolArgs["session_id"] = *sessionID
		}
		if *taskID != "" {
			toolArgs["task_id"] = *taskID
		}

	default:
		return fmt.Errorf("%w: %q", ErrUnknownCommand, cmd)
	}

	return callDaemonMCP(ctx, cfg, toolName, toolArgs, stdout)
}

func runOpenHUD(ctx context.Context, args []string, stdout io.Writer) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return fmt.Errorf("resolve home directory: %w", err)
	}
	fs := flag.NewFlagSet("hud", flag.ContinueOnError)
	fs.SetOutput(stdout)
	hudURL := fs.String("url", defaultHUDURL, "local Web HUD URL")
	tokenFile := fs.String("token-file", filepath.Join(home, ".agent-bridge", "token"), "path to bearer token file")
	printOnly := fs.Bool("print-only", false, "print the tokenized HUD URL instead of opening a browser")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(fs.Args(), " "))
	}
	token, err := readToken(*tokenFile)
	if err != nil {
		return err
	}
	base := strings.TrimRight(strings.TrimSpace(*hudURL), "#")
	fullURL := base + "#token=" + url.QueryEscape(token)
	if *printOnly || runtime.GOOS != "darwin" {
		_, err := fmt.Fprintln(stdout, fullURL)
		return err
	}
	if err := exec.CommandContext(ctx, "open", fullURL).Run(); err != nil {
		return fmt.Errorf("open Web HUD: %w", err)
	}
	_, err = fmt.Fprintf(stdout, "opened Web HUD at %s\n", base)
	return err
}

func callDaemonMCP(ctx context.Context, cfg clientFlags, toolName string, args map[string]any, stdout io.Writer) error {
	token, err := readToken(cfg.tokenFile)
	if err != nil {
		return err
	}

	httpClient := &http.Client{
		Timeout:   135 * time.Second,
		Transport: bearerRoundTripper{token: token, base: http.DefaultTransport},
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "agent-bridge-cli", Version: buildVersion()}, nil)
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   cfg.url,
		HTTPClient: httpClient,
	}, nil)
	if err != nil {
		return fmt.Errorf("connect to daemon at %s (is 'agent-bridge daemon' running?): %w", cfg.url, err)
	}
	defer func() { _ = session.Close() }()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{
		Name:      toolName,
		Arguments: args,
	})
	if err != nil {
		return fmt.Errorf("call %s: %w", toolName, err)
	}

	text := extractToolText(res)
	if res.IsError {
		if text == "" {
			text = "tool call failed"
		}
		return errors.New(text)
	}
	return writePrettyJSONOrText(stdout, text)
}

func readToken(path string) (string, error) {
	if env := strings.TrimSpace(os.Getenv("AGENT_BRIDGE_TOKEN")); env != "" {
		return env, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read token file %s: %w", path, err)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", fmt.Errorf("token file %s is empty", path)
	}
	return token, nil
}

func extractToolText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	var parts []string
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok && tc.Text != "" {
			parts = append(parts, tc.Text)
		}
	}
	return strings.Join(parts, "\n")
}

func writePrettyJSONOrText(stdout io.Writer, text string) error {
	trimmed := strings.TrimSpace(text)
	var pretty bytes.Buffer
	if json.Valid([]byte(trimmed)) && json.Indent(&pretty, []byte(trimmed), "", "  ") == nil {
		pretty.WriteByte('\n')
		_, err := stdout.Write(pretty.Bytes())
		return err
	}
	_, err := fmt.Fprintln(stdout, text)
	return err
}

type bearerRoundTripper struct {
	token string
	base  http.RoundTripper
}

func (b bearerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	if b.token != "" {
		clone.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.base.RoundTrip(clone)
}
