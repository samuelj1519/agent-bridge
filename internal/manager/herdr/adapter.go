// Package herdr implements manager.Adapter for the Herdr TUI Unix socket API (Protocol 22).
package herdr

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/worker"
)

const (
	expectedProtocol   = 22
	defaultCallTimeout = 10 * time.Second
	maxLineBytes       = 4 * 1024 * 1024
)

// Adapter talks to one or more local Herdr TUI Unix sockets (Protocol 22).
type Adapter struct {
	// SocketPaths optionally overrides auto-discovery for testing or explicit config.
	SocketPaths []string
	// CallTimeout limits single RPC round-trips; defaults to 10s when zero.
	CallTimeout time.Duration
}

// Kind returns manager.KindHerdr.
func (a *Adapter) Kind() manager.Kind {
	return manager.KindHerdr
}

// Discover probes candidate Herdr sockets via ping and accepts Protocol 22 servers.
func (a *Adapter) Discover(ctx context.Context) ([]manager.Endpoint, error) {
	paths := a.candidateSockets()
	endpoints := make([]manager.Endpoint, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		var pong pongResult
		if err := a.call(ctx, p, "ping", map[string]any{}, &pong); err != nil {
			continue
		}
		if pong.Type != "pong" || pong.Protocol != expectedProtocol {
			continue
		}
		endpoints = append(endpoints, manager.Endpoint{
			Kind:    manager.KindHerdr,
			ID:      "herdr:" + filepath.Base(p),
			Address: p,
			Version: pong.Version,
		})
	}
	return endpoints, nil
}

// ListSessions fetches active detected/managed agents via agent.list.
func (a *Adapter) ListSessions(ctx context.Context, ep manager.Endpoint) ([]manager.Session, error) {
	var res agentListResult
	if err := a.call(ctx, ep.Address, "agent.list", map[string]any{}, &res); err != nil {
		return nil, err
	}
	out := make([]manager.Session, 0, len(res.Agents))
	for _, ag := range res.Agents {
		out = append(out, toSession(ep.Address, ag))
	}
	return out, nil
}

// SpawnSession creates a workspace pane in Herdr and starts the requested agent in it.
func (a *Adapter) SpawnSession(ctx context.Context, ep manager.Endpoint, req manager.SpawnRequest) (manager.Session, error) {
	wsParams := map[string]any{"focus": false}
	if req.Cwd != "" {
		wsParams["cwd"] = req.Cwd
	}
	if req.Title != "" {
		wsParams["label"] = req.Title
	}
	if len(req.Env) > 0 {
		wsParams["env"] = req.Env
	}
	var wsRaw map[string]any
	if err := a.call(ctx, ep.Address, "workspace.create", wsParams, &wsRaw); err != nil {
		return manager.Session{}, err
	}
	paneID := extractPaneID(wsRaw)
	if paneID == "" {
		return manager.Session{}, errors.New("herdr workspace.create did not return a pane_id")
	}

	kind := strings.TrimSpace(req.Labels["bridge.worker"])
	if kind == "" {
		kind = worker.DetectFromCommand(req.Command)
	}
	name := strings.TrimSpace(req.Title)
	if name == "" {
		name = kind + "-" + paneID
	}
	var args []string
	if len(req.Command) > 1 {
		args = req.Command[1:]
	}
	startParams := map[string]any{
		"pane_id": paneID,
		"name":    name,
		"kind":    kind,
		"args":    args,
	}
	var startRaw json.RawMessage
	if err := a.call(ctx, ep.Address, "agent.start", startParams, &startRaw); err != nil {
		// Best-effort cleanup of the newly created pane if agent.start fails.
		_ = a.call(ctx, ep.Address, "pane.close", map[string]any{"pane_id": paneID}, nil)
		return manager.Session{}, err
	}

	return manager.Session{
		Manager:   manager.KindHerdr,
		Endpoint:  ep.Address,
		NativeID:  paneID,
		Title:     name,
		Worker:    kind,
		Cwd:       req.Cwd,
		State:     manager.StateStarting,
		AttachCmd: "herdr pane focus " + paneID,
		UpdatedAt: time.Now().UTC(),
	}, nil
}

// SendInput sends a prompt to a Herdr agent pane via agent.prompt.
func (a *Adapter) SendInput(ctx context.Context, sess manager.Session, text string) error {
	var res json.RawMessage
	return a.call(ctx, sess.Endpoint, "agent.prompt", map[string]any{
		"target": sess.NativeID,
		"text":   text,
	}, &res)
}

// SendKeys injects key presses into a Herdr agent pane via agent.send_keys.
func (a *Adapter) SendKeys(ctx context.Context, sess manager.Session, keys []string) error {
	var res json.RawMessage
	return a.call(ctx, sess.Endpoint, "agent.send_keys", map[string]any{
		"target": sess.NativeID,
		"keys":   keys,
	}, &res)
}

// Interrupt sends ctrl+c to the target pane (twice when force is true).
func (a *Adapter) Interrupt(ctx context.Context, sess manager.Session, force bool) error {
	keys := []string{"ctrl+c"}
	if force {
		keys = []string{"ctrl+c", "ctrl+c"}
	}
	return a.SendKeys(ctx, sess, keys)
}

// ReadScreen retrieves stripped recent output for a Herdr agent pane via agent.read.
func (a *Adapter) ReadScreen(ctx context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	if lines <= 0 {
		lines = 40
	}
	var res paneReadResult
	if err := a.call(ctx, sess.Endpoint, "agent.read", map[string]any{
		"target":     sess.NativeID,
		"source":     "recent",
		"lines":      lines,
		"strip_ansi": true,
	}, &res); err != nil {
		return manager.ScreenSnapshot{}, err
	}
	rawText := res.Text
	if res.Read != nil && res.Read.Text != "" {
		rawText = res.Read.Text
	}
	cleaned := worker.CleanScreen(rawText, lines)
	return manager.ScreenSnapshot{
		Text:       cleaned,
		ScreenHash: manager.HashScreen(cleaned),
		CapturedAt: time.Now().UTC(),
	}, nil
}

// ReadScreenANSI fetches recent terminal text with SGR ANSI sequences preserved when supported
// by herdr (`format: "ansi"`), falling back cleanly to ReadScreen on RPC error.
func (a *Adapter) ReadScreenANSI(ctx context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	if lines <= 0 {
		lines = 40
	}
	var res paneReadResult
	if err := a.call(ctx, sess.Endpoint, "agent.read", map[string]any{
		"target": sess.NativeID,
		"source": "recent",
		"lines":  lines,
		"format": "ansi",
	}, &res); err != nil {
		return a.ReadScreen(ctx, sess, lines)
	}
	rawText := res.Text
	if res.Read != nil && res.Read.Text != "" {
		rawText = res.Read.Text
	}
	cleaned := worker.CleanScreen(rawText, lines)
	ansiText := worker.SanitizeANSI(rawText, lines)
	return manager.ScreenSnapshot{
		Text:       cleaned,
		ANSIText:   ansiText,
		ANSI:       true,
		ScreenHash: manager.HashScreen(cleaned),
		CapturedAt: time.Now().UTC(),
	}, nil
}

// Subscribe streams pane agent status, detection, exit, and close events from Herdr.
func (a *Adapter) Subscribe(ctx context.Context, ep manager.Endpoint, onEvent func(manager.Event)) error {
	conn, err := dialUnix(ctx, ep.Address)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()

	stopClose := context.AfterFunc(ctx, func() {
		_ = conn.Close()
	})
	defer stopClose()

	reader := bufio.NewReaderSize(conn, 64*1024)
	_ = conn.SetDeadline(time.Now().Add(a.timeout()))
	req := wireRequest{
		ID:     "sub-1",
		Method: "events.subscribe",
		Params: map[string]any{
			"subscriptions": []map[string]string{
				{"type": "pane.agent_status_changed"},
				{"type": "pane.agent_detected"},
				{"type": "pane.exited"},
				{"type": "pane.closed"},
			},
		},
	}
	if err := writeLine(conn, req); err != nil {
		return fmt.Errorf("herdr subscribe write: %w", err)
	}
	ackLine, err := readLine(reader)
	if err != nil {
		return fmt.Errorf("herdr subscribe ack: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	var ack wireResponse
	if err := json.Unmarshal(ackLine, &ack); err != nil {
		return fmt.Errorf("herdr decode subscribe ack: %w", err)
	}
	if ack.Error != nil {
		return fmt.Errorf("herdr subscribe error: %s", ack.Error.Message)
	}

	for {
		line, err := readLine(reader)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			onEvent(manager.Event{
				Manager:   manager.KindHerdr,
				Endpoint:  ep.Address,
				Kind:      manager.EventDisconnected,
				Detail:    err.Error(),
				Timestamp: time.Now().UTC(),
			})
			return err
		}
		var ev subEnvelope
		if err := json.Unmarshal(line, &ev); err != nil || ev.Event == "" {
			continue
		}
		if mapped, ok := decodeSubEvent(ep.Address, ev); ok {
			onEvent(mapped)
		}
	}
}

func (a *Adapter) timeout() time.Duration {
	if a.CallTimeout > 0 {
		return a.CallTimeout
	}
	return defaultCallTimeout
}

func (a *Adapter) candidateSockets() []string {
	if len(a.SocketPaths) > 0 {
		return a.SocketPaths
	}
	var out []string
	if env := strings.TrimSpace(os.Getenv("HERDR_SOCKET")); env != "" {
		out = append(out, env)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		out = append(out, filepath.Join(xdg, "herdr", "herdr.sock"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, filepath.Join(home, ".config", "herdr", "herdr.sock"))
	}
	return out
}

// Herdr Protocol 22 serves one request per short-lived Unix socket connection.
func (a *Adapter) call(ctx context.Context, socketPath, method string, params any, out any) error {
	callCtx, cancel := context.WithTimeout(ctx, a.timeout())
	defer cancel()

	conn, err := dialUnix(callCtx, socketPath)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	stopClose := context.AfterFunc(callCtx, func() { _ = conn.Close() })
	defer stopClose()
	if deadline, ok := callCtx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}

	if err := writeLine(conn, wireRequest{ID: "1", Method: method, Params: params}); err != nil {
		return fmt.Errorf("herdr %s write: %w", method, err)
	}
	line, err := readLine(bufio.NewReaderSize(conn, 64*1024))
	if err != nil {
		return fmt.Errorf("herdr %s read: %w", method, err)
	}
	var resp wireResponse
	if err := json.Unmarshal(line, &resp); err != nil {
		return fmt.Errorf("herdr %s decode: %w", method, err)
	}
	if resp.Error != nil {
		return fmt.Errorf("herdr %s error: %s", method, resp.Error.Message)
	}
	if out != nil && len(resp.Result) > 0 {
		if err := json.Unmarshal(resp.Result, out); err != nil {
			return fmt.Errorf("herdr %s unmarshal result: %w", method, err)
		}
	}
	return nil
}

func dialUnix(ctx context.Context, socketPath string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("dial herdr %s: %w", socketPath, err)
	}
	return conn, nil
}

func writeLine(conn net.Conn, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = conn.Write(data)
	return err
}

func readLine(reader *bufio.Reader) ([]byte, error) {
	var buf []byte
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err != nil {
			return nil, err
		}
		buf = append(buf, chunk...)
		if len(buf) > maxLineBytes {
			return nil, errors.New("herdr frame exceeded size limit")
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

func extractPaneID(raw map[string]any) string {
	if id, ok := raw["pane_id"].(string); ok && id != "" {
		return id
	}
	if id, ok := raw["active_pane_id"].(string); ok && id != "" {
		return id
	}
	if ws, ok := raw["workspace"].(map[string]any); ok {
		if id, ok := ws["active_pane_id"].(string); ok && id != "" {
			return id
		}
		if id, ok := ws["pane_id"].(string); ok && id != "" {
			return id
		}
	}
	return ""
}

func toSession(endpoint string, ag agentInfo) manager.Session {
	workerKind := "generic"
	if ag.Agent != nil && *ag.Agent != "" {
		workerKind = worker.DetectFromCommand([]string{*ag.Agent})
	} else if ag.DisplayAgent != nil && *ag.DisplayAgent != "" {
		workerKind = worker.DetectFromCommand([]string{*ag.DisplayAgent})
	}

	cwd := ""
	if ag.ForegroundCwd != nil && *ag.ForegroundCwd != "" {
		cwd = *ag.ForegroundCwd
	} else if ag.Cwd != nil {
		cwd = *ag.Cwd
	}

	title := ""
	if ag.Name != nil && strings.TrimSpace(*ag.Name) != "" {
		title = strings.TrimSpace(*ag.Name)
	} else if ag.Title != nil && strings.TrimSpace(*ag.Title) != "" {
		title = strings.TrimSpace(*ag.Title)
	} else if cwd != "" {
		title = fmt.Sprintf("%s (%s)", workerKind, filepath.Base(cwd))
	} else {
		title = ag.PaneID
	}

	return manager.Session{
		Manager:   manager.KindHerdr,
		Endpoint:  endpoint,
		NativeID:  ag.PaneID,
		Title:     title,
		Worker:    workerKind,
		Cwd:       cwd,
		State:     mapAgentStatus(ag.AgentStatus),
		AttachCmd: "herdr pane focus " + ag.PaneID,
		UpdatedAt: time.Now().UTC(),
	}
}

func mapAgentStatus(status string) manager.State {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "working":
		return manager.StateWorking
	case "blocked":
		return manager.StateNeedsApproval
	case "error", "failed":
		return manager.StateFailed
	case "idle", "done":
		return manager.StateIdle
	default:
		return manager.StateIdle
	}
}

func decodeSubEvent(endpoint string, env subEnvelope) (manager.Event, bool) {
	now := time.Now().UTC()
	var data struct {
		PaneID      string  `json:"pane_id"`
		AgentStatus string  `json:"agent_status"`
		Title       *string `json:"title"`
		ExitCode    *int    `json:"exit_code"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || data.PaneID == "" {
		return manager.Event{}, false
	}

	switch env.Event {
	case "pane.agent_status_changed", "pane.agent_detected":
		detail := ""
		if data.Title != nil {
			detail = strings.TrimSpace(*data.Title)
		}
		return manager.Event{
			Manager:   manager.KindHerdr,
			Endpoint:  endpoint,
			NativeID:  data.PaneID,
			Kind:      manager.EventStateChanged,
			State:     mapAgentStatus(data.AgentStatus),
			Detail:    detail,
			Timestamp: now,
		}, true
	case "pane.exited", "pane.closed":
		st := manager.StateExited
		if data.ExitCode != nil && *data.ExitCode != 0 {
			st = manager.StateFailed
		}
		return manager.Event{
			Manager:   manager.KindHerdr,
			Endpoint:  endpoint,
			NativeID:  data.PaneID,
			Kind:      manager.EventSessionExited,
			State:     st,
			ExitCode:  data.ExitCode,
			Detail:    env.Event,
			Timestamp: now,
		}, true
	default:
		return manager.Event{}, false
	}
}

type wireRequest struct {
	ID     string `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params"`
}

type wireResponse struct {
	ID     string          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *wireError      `json:"error"`
}

type wireError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type pongResult struct {
	Type     string `json:"type"`
	Version  string `json:"version"`
	Protocol int    `json:"protocol"`
}

type agentListResult struct {
	Type   string      `json:"type"`
	Agents []agentInfo `json:"agents"`
}

type agentInfo struct {
	PaneID        string  `json:"pane_id"`
	WorkspaceID   string  `json:"workspace_id"`
	Name          *string `json:"name"`
	Title         *string `json:"title"`
	Agent         *string `json:"agent"`
	DisplayAgent  *string `json:"display_agent"`
	AgentStatus   string  `json:"agent_status"`
	Cwd           *string `json:"cwd"`
	ForegroundCwd *string `json:"foreground_cwd"`
}

type paneReadResult struct {
	Type string `json:"type"`
	Text string `json:"text"`
	Read *struct {
		Text string `json:"text"`
	} `json:"read"`
}

type subEnvelope struct {
	Event string          `json:"event"`
	Data  json.RawMessage `json:"data"`
}
