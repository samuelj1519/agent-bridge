// Package herdrcore implements manager.Adapter for the herdr-core (hc) JSON-RPC 2.0 Unix socket API.
package herdrcore

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/worker"
)

const (
	defaultCallTimeout = 10 * time.Second
	maxLineBytes       = 4 * 1024 * 1024
)

var terminalIDShape = regexp.MustCompile(`^t[0-9]+[a-z0-9]*$`)

// Adapter talks to one or more local herdr-core Unix sockets.
type Adapter struct {
	// SocketPaths optionally overrides auto-discovery for testing or explicit config.
	SocketPaths []string
	// CallTimeout limits single RPC round-trips; defaults to 10s when zero.
	CallTimeout time.Duration
}

// Kind returns manager.KindHerdrCore.
func (a *Adapter) Kind() manager.Kind {
	return manager.KindHerdrCore
}

// Discover finds reachable herdr-core Unix sockets and verifies them via hello.
func (a *Adapter) Discover(ctx context.Context) ([]manager.Endpoint, error) {
	paths := a.candidateSockets()
	endpoints := make([]manager.Endpoint, 0, len(paths))
	seen := make(map[string]bool, len(paths))
	for _, p := range paths {
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		info, err := a.hello(ctx, p)
		if err != nil {
			continue
		}
		endpoints = append(endpoints, manager.Endpoint{
			Kind:    manager.KindHerdrCore,
			ID:      info.Core.ID,
			Address: p,
			Version: info.Version,
		})
	}
	return endpoints, nil
}

// ListSessions returns all terminals (including recently finished ones) from ep.
func (a *Adapter) ListSessions(ctx context.Context, ep manager.Endpoint) ([]manager.Session, error) {
	var res listResult
	if err := a.call(ctx, ep.Address, "terminal.list", map[string]any{"all": true}, &res); err != nil {
		return nil, err
	}
	out := make([]manager.Session, 0, len(res.Terminals))
	for _, term := range res.Terminals {
		out = append(out, toSession(ep.Address, term))
	}
	return out, nil
}

// SpawnSession runs a worker command in a new persistent herdr-core terminal.
func (a *Adapter) SpawnSession(ctx context.Context, ep manager.Endpoint, req manager.SpawnRequest) (manager.Session, error) {
	labels := make(map[string]string, len(req.Labels)+1)
	maps.Copy(labels, req.Labels)
	if title := strings.TrimSpace(req.Title); title != "" {
		labels["bridge.title"] = title
	}

	params := map[string]any{
		"argv":           req.Command,
		"outlive_parent": true,
	}
	if req.Cwd != "" {
		params["cwd"] = req.Cwd
	}
	if name := safeTerminalName(req.Title); name != "" {
		params["name"] = name
	}
	if len(req.Env) > 0 {
		params["env"] = req.Env
	}
	if len(labels) > 0 {
		params["labels"] = labels
	}
	var term hcTerminal
	if err := a.call(ctx, ep.Address, "terminal.run", params, &term); err != nil {
		return manager.Session{}, err
	}
	return toSession(ep.Address, term), nil
}

// SendInput pastes text and presses Enter in the target terminal.
func (a *Adapter) SendInput(ctx context.Context, sess manager.Session, text string) error {
	params := map[string]any{
		"terminal": sess.NativeID,
		"text":     text,
	}
	var res json.RawMessage
	return a.call(ctx, sess.Endpoint, "terminal.send", params, &res)
}

// SendKeys injects key sequences (e.g. ["enter"] or ["ctrl+c"]) into the target terminal.
func (a *Adapter) SendKeys(ctx context.Context, sess manager.Session, keys []string) error {
	params := map[string]any{
		"terminal": sess.NativeID,
		"keys":     keys,
	}
	var res json.RawMessage
	return a.call(ctx, sess.Endpoint, "terminal.keys", params, &res)
}

// Interrupt sends the stop key (or kills the terminal when force is true).
func (a *Adapter) Interrupt(ctx context.Context, sess manager.Session, force bool) error {
	method := "terminal.interrupt"
	if force {
		method = "terminal.kill"
	}
	var res json.RawMessage
	return a.call(ctx, sess.Endpoint, method, map[string]any{"terminal": sess.NativeID}, &res)
}

// ReadScreen retrieves cleaned terminal screen/history text and computes its screen hash.
func (a *Adapter) ReadScreen(ctx context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	if lines <= 0 {
		lines = 40
	}
	params := map[string]any{
		"terminal": sess.NativeID,
		"lines":    lines,
	}
	var res readResult
	if err := a.call(ctx, sess.Endpoint, "terminal.read", params, &res); err != nil {
		return manager.ScreenSnapshot{}, err
	}
	cleaned := worker.CleanScreen(res.Text, lines)
	return manager.ScreenSnapshot{
		Text:       cleaned,
		ScreenHash: manager.HashScreen(cleaned),
		CapturedAt: time.Now().UTC(),
	}, nil
}

// Subscribe opens a dedicated plain JSON-RPC connection, calls events.subscribe,
// and forwards normalized events until ctx is canceled or the socket closes.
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
	if _, err := sendRPC[helloResult](conn, reader, 1, "hello", map[string]any{"generation": 1, "framed": false}); err != nil {
		return fmt.Errorf("herdr-core subscribe hello: %w", err)
	}
	sub, err := sendRPC[subscribeResult](conn, reader, 2, "events.subscribe", map[string]any{})
	if err != nil {
		return fmt.Errorf("herdr-core events.subscribe: %w", err)
	}
	_ = conn.SetDeadline(time.Time{})
	for _, term := range sub.Terminals {
		onEvent(eventFromTerminal(ep.Address, term))
	}

	for {
		line, err := readLine(reader)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			onEvent(manager.Event{
				Manager:   manager.KindHerdrCore,
				Endpoint:  ep.Address,
				Kind:      manager.EventDisconnected,
				Detail:    err.Error(),
				Timestamp: time.Now().UTC(),
			})
			return err
		}
		var notif rpcNotification
		if err := json.Unmarshal(line, &notif); err != nil {
			continue
		}
		if notif.Method == "" || len(notif.Params) == 0 {
			continue
		}
		for _, ev := range a.decodeNotification(ep.Address, notif.Params) {
			onEvent(ev)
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
	if env := strings.TrimSpace(os.Getenv("HC_SOCKET")); env != "" {
		out = append(out, env)
	}
	var stateRoots []string
	if xdg := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); xdg != "" {
		stateRoots = append(stateRoots, filepath.Join(xdg, "herdr-core"))
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		stateRoots = append(stateRoots, filepath.Join(home, ".local", "state", "herdr-core"))
	}
	for _, root := range stateRoots {
		matches, err := filepath.Glob(filepath.Join(root, "*", "*.sock"))
		if err == nil {
			out = append(out, matches...)
		}
	}
	return out
}

func (a *Adapter) hello(ctx context.Context, socketPath string) (helloResult, error) {
	var res helloResult
	err := a.callRaw(ctx, socketPath, "hello", map[string]any{"generation": 1, "framed": false}, &res)
	return res, err
}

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

	reader := bufio.NewReaderSize(conn, 64*1024)
	if _, err := sendRPC[helloResult](conn, reader, 1, "hello", map[string]any{"generation": 1, "framed": false}); err != nil {
		return fmt.Errorf("herdr-core hello: %w", err)
	}
	raw, err := sendRPC[json.RawMessage](conn, reader, 2, method, params)
	if err != nil {
		return fmt.Errorf("herdr-core %s: %w", method, err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

func (a *Adapter) callRaw(ctx context.Context, socketPath, method string, params any, out any) error {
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

	reader := bufio.NewReaderSize(conn, 64*1024)
	raw, err := sendRPC[json.RawMessage](conn, reader, 1, method, params)
	if err != nil {
		return fmt.Errorf("herdr-core %s: %w", method, err)
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return fmt.Errorf("decode %s result: %w", method, err)
		}
	}
	return nil
}

func dialUnix(ctx context.Context, socketPath string) (net.Conn, error) {
	var d net.Dialer
	conn, err := d.DialContext(ctx, "unix", socketPath)
	if err != nil {
		return nil, fmt.Errorf("dial herdr-core %s: %w", socketPath, err)
	}
	return conn, nil
}

func sendRPC[T any](conn net.Conn, reader *bufio.Reader, id int, method string, params any) (T, error) {
	var zero T
	req := rpcRequest{
		JSONRPC: "2.0",
		ID:      id,
		Method:  method,
		Params:  params,
	}
	data, err := json.Marshal(req)
	if err != nil {
		return zero, err
	}
	data = append(data, '\n')
	if _, err := conn.Write(data); err != nil {
		return zero, err
	}

	for {
		line, err := readLine(reader)
		if err != nil {
			return zero, err
		}
		var resp rpcResponse
		if err := json.Unmarshal(line, &resp); err != nil {
			return zero, fmt.Errorf("decode json-rpc response: %w", err)
		}
		if resp.ID == nil || *resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return zero, fmt.Errorf("rpc error %d: %s", resp.Error.Code, resp.Error.Message)
		}
		var out T
		if err := json.Unmarshal(resp.Result, &out); err != nil {
			return zero, fmt.Errorf("unmarshal result: %w", err)
		}
		return out, nil
	}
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
			return nil, errors.New("herdr-core frame exceeded size limit")
		}
		if !isPrefix {
			return buf, nil
		}
	}
}

// safeTerminalName converts a human title into a valid herdr-core terminal name
// (1-32 of a-z, 0-9, -, _, ., starting with a-z/0-9, and not shaped like an id `t7`).
// Returns empty string when no valid ASCII slug can be formed, letting herdr-core omit `name`.
func safeTerminalName(title string) string {
	var b strings.Builder
	prevSep := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9')
		switch {
		case isAlnum:
			b.WriteRune(r)
			prevSep = false
		case r == '_' || r == '.':
			if b.Len() > 0 && !prevSep {
				b.WriteRune(r)
				prevSep = true
			}
		case r == '-' || r == ' ' || r == '\t' || r == '/':
			if b.Len() > 0 && !prevSep {
				b.WriteByte('-')
				prevSep = true
			}
		}
		if b.Len() >= 32 {
			break
		}
	}
	slug := strings.TrimRight(b.String(), "-_.")
	if slug == "" || terminalIDShape.MatchString(slug) {
		return ""
	}
	return slug
}

func toSession(endpoint string, t hcTerminal) manager.Session {
	title := strings.TrimSpace(t.Title)
	if title == "" {
		title = strings.TrimSpace(t.Labels["bridge.title"])
	}
	if title == "" && t.Name != nil {
		title = strings.TrimSpace(*t.Name)
	}
	if title == "" {
		title = t.Address
	}

	eff, _ := effectiveStatus(t)
	workerKind := worker.DetectFromCommand(t.Argv)
	if workerKind == "generic" && eff != nil && eff.App != "" {
		workerKind = worker.DetectFromCommand([]string{eff.App})
	}

	updated := time.Now().UTC()
	if t.StatusMs != nil && *t.StatusMs > 0 {
		updated = time.UnixMilli(int64(*t.StatusMs)).UTC()
	} else if t.CreatedMs > 0 {
		updated = time.UnixMilli(int64(t.CreatedMs)).UTC()
	}

	return manager.Session{
		Manager:   manager.KindHerdrCore,
		Endpoint:  endpoint,
		NativeID:  t.Address,
		Title:     title,
		Worker:    workerKind,
		Cwd:       t.Cwd,
		State:     mapTerminalState(t),
		ExitCode:  t.ExitCode,
		AttachCmd: "hc attach " + t.Address,
		UpdatedAt: updated,
	}
}

func eventFromTerminal(endpoint string, t hcTerminal) manager.Event {
	sess := toSession(endpoint, t)
	evKind := manager.EventStateChanged
	if sess.State == manager.StateExited || sess.State == manager.StateFailed {
		evKind = manager.EventSessionExited
	}
	eff, recKey := effectiveStatus(t)
	detail := statusHint(eff)
	if detail == "" && recKey != "" {
		detail = recKey
	}
	return manager.Event{
		Manager:   manager.KindHerdrCore,
		Endpoint:  endpoint,
		NativeID:  sess.NativeID,
		Kind:      evKind,
		State:     sess.State,
		Title:     sess.Title,
		Worker:    sess.Worker,
		Cwd:       sess.Cwd,
		ExitCode:  t.ExitCode,
		Detail:    detail,
		Timestamp: time.Now().UTC(),
	}
}

// effectiveStatus rolls up root `status` and sub-record `records` (e.g. Codex's
// `records["startup/trust"]` / `records["startup/hooks"]`) using strict priority:
// blocked > error > working > done/idle.
func effectiveStatus(t hcTerminal) (*hcStatus, string) {
	best := t.Status
	bestKey := ""
	bestRank := statusRank(best)

	if len(t.Records) > 0 {
		keys := make([]string, 0, len(t.Records))
		for k := range t.Records {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			rec := t.Records[k]
			r := statusRank(&rec)
			if r > bestRank {
				copyRec := rec
				best = &copyRec
				bestKey = k
				bestRank = r
			}
		}
	}
	return best, bestKey
}

func statusRank(st *hcStatus) int {
	if st == nil {
		return 0
	}
	switch strings.ToLower(st.State) {
	case "blocked":
		return 4
	case "error":
		return 3
	case "working":
		return 2
	case "done", "idle":
		return 1
	default:
		return 0
	}
}

func mapTerminalState(t hcTerminal) manager.State {
	if t.State == "finished" {
		if t.ExitCode != nil && *t.ExitCode != 0 {
			return manager.StateFailed
		}
		if t.Reason != nil && (*t.Reason == "killed" || *t.Reason == "signaled" || *t.Reason == "holder_lost") {
			return manager.StateFailed
		}
		return manager.StateExited
	}
	eff, _ := effectiveStatus(t)
	if eff == nil {
		return manager.StateIdle
	}
	switch strings.ToLower(eff.State) {
	case "working":
		return manager.StateWorking
	case "blocked":
		if eff.Kind != nil && strings.EqualFold(*eff.Kind, "question") {
			return manager.StateNeedsInput
		}
		return manager.StateNeedsApproval
	case "error":
		return manager.StateFailed
	default:
		return manager.StateIdle
	}
}

func statusHint(st *hcStatus) string {
	if st == nil {
		return ""
	}
	if strings.TrimSpace(st.Msg) != "" {
		return strings.TrimSpace(st.Msg)
	}
	return strings.TrimSpace(st.Title)
}

func (a *Adapter) decodeNotification(endpoint string, params json.RawMessage) []manager.Event {
	// Native herdr-core 0.1.20 event envelope:
	// {"type":"created|finished|removed|status|missed|...", "seq":N, "terminal":"t3", "data":{...}}
	var envelope struct {
		Type     string          `json:"type"`
		Seq      uint64          `json:"seq"`
		Terminal string          `json:"terminal"`
		Data     json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(params, &envelope); err != nil || envelope.Type == "" {
		return nil
	}
	now := time.Now().UTC()

	switch envelope.Type {
	case "missed":
		var missed struct {
			Terminals []hcTerminal `json:"terminals"`
		}
		if err := json.Unmarshal(envelope.Data, &missed); err != nil {
			return nil
		}
		out := make([]manager.Event, 0, len(missed.Terminals))
		for _, t := range missed.Terminals {
			out = append(out, eventFromTerminal(endpoint, t))
		}
		return out

	case "created":
		var t hcTerminal
		if err := json.Unmarshal(envelope.Data, &t); err != nil {
			return nil
		}
		if t.Address == "" {
			t.Address = envelope.Terminal
		}
		return []manager.Event{eventFromTerminal(endpoint, t)}

	case "finished":
		var fin struct {
			ExitCode *int    `json:"exit_code"`
			Reason   *string `json:"reason"`
		}
		_ = json.Unmarshal(envelope.Data, &fin)
		t := hcTerminal{
			Address:  envelope.Terminal,
			State:    "finished",
			ExitCode: fin.ExitCode,
			Reason:   fin.Reason,
		}
		detail := ""
		if fin.Reason != nil {
			detail = *fin.Reason
		}
		if detail == "" && fin.ExitCode != nil && *fin.ExitCode != 0 {
			detail = fmt.Sprintf("exit code %d", *fin.ExitCode)
		}
		return []manager.Event{{
			Manager:   manager.KindHerdrCore,
			Endpoint:  endpoint,
			NativeID:  envelope.Terminal,
			Kind:      manager.EventSessionExited,
			State:     mapTerminalState(t),
			ExitCode:  fin.ExitCode,
			Detail:    detail,
			Timestamp: now,
		}}

	case "removed":
		if envelope.Terminal == "" {
			return nil
		}
		return []manager.Event{{
			Manager:   manager.KindHerdrCore,
			Endpoint:  endpoint,
			NativeID:  envelope.Terminal,
			Kind:      manager.EventSessionExited,
			State:     manager.StateExited,
			Detail:    "removed",
			Timestamp: now,
		}}

	case "status":
		if envelope.Terminal == "" {
			return nil
		}
		var delta struct {
			Status  *hcStatus           `json:"status"`
			Records map[string]hcStatus `json:"records"`
		}
		if err := json.Unmarshal(envelope.Data, &delta); err != nil {
			return nil
		}
		t := hcTerminal{
			Address: envelope.Terminal,
			State:   "live",
			Status:  delta.Status,
			Records: delta.Records,
		}
		return []manager.Event{eventFromTerminal(endpoint, t)}

	case "foreground", "title", "labels", "size", "keep", "name":
		// Metadata-only events; do not emit spurious state transitions.
		return nil

	default:
		return nil
	}
}

type rpcRequest struct {
	JSONRPC string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      *int            `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *rpcError       `json:"error"`
}

type rpcNotification struct {
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type helloResult struct {
	Generation uint32 `json:"generation"`
	Version    string `json:"version"`
	Core       struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"core"`
}

type listResult struct {
	Terminals []hcTerminal `json:"terminals"`
}

type readResult struct {
	Text string `json:"text"`
}

type subscribeResult struct {
	Seq       uint64       `json:"seq"`
	Terminals []hcTerminal `json:"terminals"`
}

type hcStatus struct {
	App   string  `json:"app"`
	State string  `json:"state"`
	Kind  *string `json:"kind"`
	Msg   string  `json:"msg"`
	Title string  `json:"title"`
}

type hcTerminal struct {
	Address   string              `json:"address"`
	Argv      []string            `json:"argv"`
	Cwd       string              `json:"cwd"`
	State     string              `json:"state"`
	Title     string              `json:"title"`
	Name      *string             `json:"name"`
	Labels    map[string]string   `json:"labels"`
	ExitCode  *int                `json:"exit_code"`
	Reason    *string             `json:"reason"`
	Status    *hcStatus           `json:"status"`
	Records   map[string]hcStatus `json:"records"`
	StatusMs  *uint64             `json:"status_ms"`
	CreatedMs uint64              `json:"created_ms"`
}
