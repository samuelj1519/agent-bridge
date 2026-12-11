// Package rex implements manager.Adapter for Superlogical Rex (CLI 1.0.1+ / API rev 31)
// using its block-level CLI commands and OSC 7501 program_status event streams.
package rex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/worker"
)

const (
	defaultCallTimeout = 10 * time.Second
	macOSBundledRexBin = "/Applications/Rex.app/Contents/Helpers/Rex Server.rex/Contents/MacOS/rex"
	terminalCreator    = "com.superlogical.terminal"
	maxCaptureBytes    = 512 * 1024
)

// Adapter drives a local (or remote -S) Rex server through the rex CLI.
type Adapter struct {
	// Binary optionally overrides looking up "rex" in PATH or /Applications/Rex.app.
	Binary string
	// Servers optionally lists explicit server addresses/host labels (e.g. "unix:///path/to/server.sock").
	// When empty, checks $REX_SERVER and falls back to the default local server ("").
	Servers []string
	// CallTimeout limits single CLI invocations; defaults to 10s when zero.
	CallTimeout time.Duration
}

// Kind returns manager.KindRex.
func (a *Adapter) Kind() manager.Kind {
	return manager.KindRex
}

// Discover finds an installed rex binary and verifies reachable server(s) via `rex whoami --json`
// without autostarting a server.
func (a *Adapter) Discover(ctx context.Context) ([]manager.Endpoint, error) {
	bin, err := a.binary()
	if err != nil {
		return nil, nil
	}
	servers := a.candidateServers()
	out := make([]manager.Endpoint, 0, len(servers))
	for _, srv := range servers {
		raw, err := a.runCmd(ctx, bin, srv, "whoami", "--json")
		if err != nil {
			continue
		}
		var info whoamiResult
		if err := json.Unmarshal(raw, &info); err != nil {
			continue
		}
		id := strings.TrimSpace(info.InstanceID)
		if id == "" {
			id = strings.TrimSpace(srv)
		}
		if id == "" {
			id = "default"
		}
		version := strings.TrimSpace(info.RexVersion)
		if version == "" {
			version = "cli"
		}
		out = append(out, manager.Endpoint{
			Kind:    manager.KindRex,
			ID:      "rex:" + id,
			Address: srv,
			Version: version,
		})
	}
	return out, nil
}

// ListSessions enumerates all Rex workspace sessions and their terminal blocks,
// enriching each block with live foreground process info and OSC 7501 program_status.
func (a *Adapter) ListSessions(ctx context.Context, ep manager.Endpoint) ([]manager.Session, error) {
	bin, err := a.binary()
	if err != nil {
		return nil, err
	}
	rexSessions, err := a.listRexSessions(ctx, bin, ep.Address)
	if err != nil {
		return nil, err
	}

	var out []manager.Session
	for _, rs := range rexSessions {
		blocks, err := a.listSessionBlocks(ctx, bin, ep.Address, rs.SessionID)
		if err != nil {
			return nil, err
		}
		for _, blk := range blocks {
			if blk.CreatorName != "" && blk.CreatorName != terminalCreator {
				continue
			}
			proc := a.queryBlockProcess(ctx, bin, ep.Address, rs.SessionID, blk.BlockID)
			statusRecs := a.queryBlockStatus(ctx, bin, ep.Address, rs.SessionID, blk.BlockID)
			out = append(out, toSession(ep.Address, blk, proc, statusRecs))
		}
	}
	return out, nil
}

// SpawnSession launches a new worker command in a background Rex terminal block via `rex run`.
func (a *Adapter) SpawnSession(ctx context.Context, ep manager.Endpoint, req manager.SpawnRequest) (manager.Session, error) {
	bin, err := a.binary()
	if err != nil {
		return manager.Session{}, err
	}
	sessionID, err := a.ensureTargetSession(ctx, bin, ep.Address, req.Cwd)
	if err != nil {
		return manager.Session{}, err
	}

	args := []string{"run", "--json", "--focus=false", "-s", sessionID}
	if req.Cwd != "" {
		args = append(args, "-c", req.Cwd)
	}
	if title := strings.TrimSpace(req.Title); title != "" {
		args = append(args, "--label", title)
	}
	if len(req.Env) > 0 {
		keys := make([]string, 0, len(req.Env))
		for k := range req.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			args = append(args, "--env", k+"="+req.Env[k])
		}
	}
	args = append(args, "--")
	args = append(args, req.Command...)

	raw, err := a.runCmd(ctx, bin, ep.Address, args...)
	if err != nil {
		return manager.Session{}, err
	}
	var created runResult
	if err := json.Unmarshal(raw, &created); err != nil {
		return manager.Session{}, fmt.Errorf("parse rex run output: %w", err)
	}
	blockID := ""
	if len(created.BlockIDs) > 0 {
		blockID = strings.TrimSpace(created.BlockIDs[0])
	}
	if blockID == "" {
		return manager.Session{}, errors.New("rex run output missing block_ids")
	}

	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = blockID
	}
	workerKind := strings.TrimSpace(req.Labels["bridge.worker"])
	if workerKind == "" {
		workerKind = worker.DetectFromCommand(req.Command)
	}

	return manager.Session{
		Manager:   manager.KindRex,
		Endpoint:  ep.Address,
		NativeID:  blockID,
		Title:     title,
		Worker:    workerKind,
		Cwd:       req.Cwd,
		State:     manager.StateStarting,
		AttachCmd: attachCmd(ep.Address, blockID),
		UpdatedAt: time.Now().UTC(),
	}, nil
}

// SendInput types text into a Rex terminal block via `rex send -s <block> -b <block>` and submits it with Enter.
func (a *Adapter) SendInput(ctx context.Context, sess manager.Session, text string) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	if _, err := a.runCmd(ctx, bin, sess.Endpoint, "send", "-s", sess.NativeID, "-b", sess.NativeID, "--", text); err != nil {
		return err
	}
	_, err = a.runCmd(ctx, bin, sess.Endpoint, "send-key", "-s", sess.NativeID, "-b", sess.NativeID, "--", "enter")
	return err
}

// SendKeys sends key sequences to a Rex terminal block via `rex send-key -s <block> -b <block>`.
func (a *Adapter) SendKeys(ctx context.Context, sess manager.Session, keys []string) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	args := append([]string{"send-key", "-s", sess.NativeID, "-b", sess.NativeID, "--"}, keys...)
	_, err = a.runCmd(ctx, bin, sess.Endpoint, args...)
	return err
}

// Interrupt sends ctrl+c to the block, or closes the block when force is true.
func (a *Adapter) Interrupt(ctx context.Context, sess manager.Session, force bool) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	if force {
		_, err = a.runCmd(ctx, bin, sess.Endpoint, "block", "close", "-s", sess.NativeID, "--", sess.NativeID)
		return err
	}
	_, err = a.runCmd(ctx, bin, sess.Endpoint, "send-key", "-s", sess.NativeID, "-b", sess.NativeID, "--", "ctrl+c")
	return err
}

// ReadScreen captures recent text from a Rex terminal block via `rex capture -s <block> -b <block> --trim`.
func (a *Adapter) ReadScreen(ctx context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	if lines <= 0 {
		lines = 40
	}
	bin, err := a.binary()
	if err != nil {
		return manager.ScreenSnapshot{}, err
	}
	raw, err := a.runCmdTail(ctx, bin, sess.Endpoint, maxCaptureBytes, "capture", "-s", sess.NativeID, "-b", sess.NativeID, "--trim")
	if err != nil {
		return manager.ScreenSnapshot{}, err
	}
	cleaned := worker.CleanScreen(string(raw), lines)
	return manager.ScreenSnapshot{
		Text:       cleaned,
		ScreenHash: manager.HashScreen(cleaned),
		CapturedAt: time.Now().UTC(),
	}, nil
}

// Subscribe streams server-level and per-session `rex events --json` NDJSON notifications until ctx is canceled.
func (a *Adapter) Subscribe(ctx context.Context, ep manager.Endpoint, onEvent func(manager.Event)) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	var (
		mu       sync.Mutex
		watching = make(map[string]bool)
		wg       sync.WaitGroup
	)
	startSessionStream := func(sessionID string) {
		if sessionID == "" {
			return
		}
		mu.Lock()
		if watching[sessionID] {
			mu.Unlock()
			return
		}
		watching[sessionID] = true
		mu.Unlock()

		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() {
				mu.Lock()
				delete(watching, sessionID)
				mu.Unlock()
			}()
			_ = a.streamEvents(subCtx, bin, ep.Address, sessionID, onEvent, nil)
		}()
	}

	if existing, err := a.listRexSessions(subCtx, bin, ep.Address); err == nil {
		for _, rs := range existing {
			startSessionStream(rs.SessionID)
		}
	}

	serverErr := a.streamEvents(subCtx, bin, ep.Address, "", onEvent, startSessionStream)
	cancel()
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if serverErr != nil {
		onEvent(manager.Event{
			Manager:   manager.KindRex,
			Endpoint:  ep.Address,
			Kind:      manager.EventDisconnected,
			Detail:    serverErr.Error(),
			Timestamp: time.Now().UTC(),
		})
		return serverErr
	}
	return errors.New("rex events stream ended")
}

func (a *Adapter) streamEvents(
	ctx context.Context,
	bin, server, sessionID string,
	onEvent func(manager.Event),
	onNewSession func(string),
) error {
	args := baseArgs(server)
	args = append(args, "events", "--json")
	if sessionID != "" {
		args = append(args, "-s", sessionID)
	}

	streamCtx, streamCancel := context.WithCancel(ctx)
	defer streamCancel()

	cmd := exec.CommandContext(streamCtx, bin, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("rex events stdout pipe: %w", err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start rex events: %w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := scanner.Bytes()
		if onNewSession != nil {
			if newSessID := detectCreatedSessionID(line); newSessID != "" {
				onNewSession(newSessID)
			}
		}
		if ev, ok := decodeRexEvent(server, line); ok {
			onEvent(ev)
		}
	}
	scanErr := scanner.Err()
	// Terminate the child process if scanner exited early (e.g. ErrTooLong) so cmd.Wait cannot hang.
	streamCancel()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanErr != nil {
		return scanErr
	}
	return waitErr
}

func (a *Adapter) listRexSessions(ctx context.Context, bin, server string) ([]rexWorkspaceSession, error) {
	raw, err := a.runCmd(ctx, bin, server, "ls", "--short=false", "--json")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Sessions []rexWorkspaceSession `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode rex ls: %w", err)
	}
	return resp.Sessions, nil
}

func (a *Adapter) listSessionBlocks(ctx context.Context, bin, server, sessionID string) ([]rexBlock, error) {
	raw, err := a.runCmd(ctx, bin, server, "block", "ls", "-s", sessionID, "--short=false", "--json")
	if err != nil {
		return nil, err
	}
	var resp struct {
		Blocks []rexBlock `json:"blocks"`
	}
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decode rex block ls: %w", err)
	}
	return resp.Blocks, nil
}

func (a *Adapter) queryBlockProcess(ctx context.Context, bin, server, sessionID, blockID string) *blockProcessResult {
	raw, err := a.runCmd(ctx, bin, server, "block", "call", "-s", sessionID, "-b", blockID, "process")
	if err != nil {
		return nil
	}
	var res blockProcessResult
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}
	return &res
}

func (a *Adapter) queryBlockStatus(ctx context.Context, bin, server, sessionID, blockID string) []programStatusRecord {
	raw, err := a.runCmd(ctx, bin, server, "block", "call", "-s", sessionID, "-b", blockID, "program_status")
	if err != nil {
		return nil
	}
	var res struct {
		Records []programStatusRecord `json:"records"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}
	return res.Records
}

func (a *Adapter) ensureTargetSession(ctx context.Context, bin, server, cwd string) (string, error) {
	sessions, err := a.listRexSessions(ctx, bin, server)
	if err == nil && len(sessions) > 0 {
		for _, s := range sessions {
			if strings.EqualFold(strings.TrimSpace(s.Label), "agent-bridge") {
				return s.SessionID, nil
			}
		}
		return sessions[0].SessionID, nil
	}
	args := []string{"new", "agent-bridge", "--json"}
	if cwd != "" {
		args = append(args, "-c", cwd)
	}
	raw, err := a.runCmd(ctx, bin, server, args...)
	if err != nil {
		return "", fmt.Errorf("create default rex session: %w", err)
	}
	var created struct {
		SessionID string `json:"session_id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.SessionID == "" {
		return "", errors.New("rex new did not return session_id")
	}
	return created.SessionID, nil
}

func (a *Adapter) binary() (string, error) {
	if b := strings.TrimSpace(a.Binary); b != "" {
		return b, nil
	}
	if p, err := exec.LookPath("rex"); err == nil {
		return p, nil
	}
	if info, err := os.Stat(macOSBundledRexBin); err == nil && !info.IsDir() {
		return macOSBundledRexBin, nil
	}
	return "", exec.ErrNotFound
}

func (a *Adapter) candidateServers() []string {
	if len(a.Servers) > 0 {
		return a.Servers
	}
	if env := strings.TrimSpace(os.Getenv("REX_SERVER")); env != "" {
		return []string{env}
	}
	return []string{""}
}

func (a *Adapter) timeout() time.Duration {
	if a.CallTimeout > 0 {
		return a.CallTimeout
	}
	return defaultCallTimeout
}

func baseArgs(server string) []string {
	args := []string{"--autostart=false"}
	if s := strings.TrimSpace(server); s != "" {
		args = append(args, "-S", s)
	}
	return args
}

func (a *Adapter) runCmd(ctx context.Context, bin, server string, subArgs ...string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, a.timeout())
	defer cancel()

	args := append(baseArgs(server), subArgs...)
	cmd := exec.CommandContext(callCtx, bin, args...)
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			if stderr := strings.TrimSpace(string(exitErr.Stderr)); stderr != "" {
				return nil, fmt.Errorf("rex %s: %w (%s)", strings.Join(subArgs, " "), err, stderr)
			}
		}
		return nil, fmt.Errorf("rex %s: %w", strings.Join(subArgs, " "), err)
	}
	return out, nil
}

// tailBuffer keeps only the most recent limit bytes written to it so large scrollback
// captures cannot allocate unbounded memory.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (tb *tailBuffer) Write(p []byte) (int, error) {
	n := len(p)
	if tb.limit <= 0 {
		return n, nil
	}
	if len(p) >= tb.limit {
		tb.buf = append(tb.buf[:0], p[len(p)-tb.limit:]...)
		return n, nil
	}
	if len(tb.buf)+len(p) > tb.limit {
		drop := len(tb.buf) + len(p) - tb.limit
		copy(tb.buf, tb.buf[drop:])
		tb.buf = tb.buf[:len(tb.buf)-drop]
	}
	tb.buf = append(tb.buf, p...)
	return n, nil
}

func (a *Adapter) runCmdTail(ctx context.Context, bin, server string, maxBytes int, subArgs ...string) ([]byte, error) {
	callCtx, cancel := context.WithTimeout(ctx, a.timeout())
	defer cancel()

	args := append(baseArgs(server), subArgs...)
	cmd := exec.CommandContext(callCtx, bin, args...)
	stdout := &tailBuffer{limit: maxBytes}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return nil, fmt.Errorf("rex %s: %w (%s)", strings.Join(subArgs, " "), err, msg)
		}
		return nil, fmt.Errorf("rex %s: %w", strings.Join(subArgs, " "), err)
	}
	return stdout.buf, nil
}

func attachCmd(server, blockID string) string {
	if s := strings.TrimSpace(server); s != "" {
		return fmt.Sprintf("rex -S %s focus %s", s, blockID)
	}
	return "rex focus " + blockID
}

func toSession(endpoint string, blk rexBlock, proc *blockProcessResult, records []programStatusRecord) manager.Session {
	best := effectiveRecord(records)

	workerKind := "generic"
	var cwd string
	var exitCode *int
	if proc != nil {
		if proc.Foreground != nil {
			workerKind = detectProcessWorker(proc.Foreground)
			cwd = proc.Foreground.Cwd
		}
		if workerKind == "generic" && proc.Child != nil {
			workerKind = detectProcessWorker(proc.Child)
		}
		if cwd == "" && proc.Child != nil {
			cwd = proc.Child.Cwd
		}
		if proc.LastExit != nil {
			code := proc.LastExit.ExitCode
			exitCode = &code
		}
	}
	if workerKind == "generic" && best != nil {
		app := best.EffectiveApp
		if app == "" {
			app = best.App
		}
		if app != "" {
			workerKind = worker.DetectFromCommand([]string{app})
		}
	}

	title := strings.TrimSpace(blk.Label)
	if title == "" && best != nil {
		title = strings.TrimSpace(best.Title)
	}
	if title == "" {
		title = blk.BlockID
	}

	state := manager.StateIdle
	if exitCode != nil {
		if *exitCode != 0 {
			state = manager.StateFailed
		} else {
			state = manager.StateExited
		}
	} else if best != nil {
		state = mapStatus(best.State, best.Kind)
	}

	return manager.Session{
		Manager:   manager.KindRex,
		Endpoint:  endpoint,
		NativeID:  blk.BlockID,
		Title:     title,
		Worker:    workerKind,
		Cwd:       cwd,
		State:     state,
		ExitCode:  exitCode,
		AttachCmd: attachCmd(endpoint, blk.BlockID),
		UpdatedAt: time.Now().UTC(),
	}
}

func detectProcessWorker(p *processEntry) string {
	if p == nil {
		return "generic"
	}
	for _, candidate := range []string{p.Name, p.Argv0, p.Path} {
		if candidate == "" {
			continue
		}
		if kind := worker.DetectFromCommand([]string{candidate}); kind != "generic" {
			return kind
		}
	}
	return "generic"
}

func effectiveRecord(records []programStatusRecord) *programStatusRecord {
	var best *programStatusRecord
	bestRank := -1
	for i := range records {
		rec := &records[i]
		r := statusRank(rec.State)
		if r > bestRank {
			best = rec
			bestRank = r
		}
	}
	return best
}

func statusRank(state string) int {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "blocked":
		return 4
	case "error", "failed":
		return 3
	case "working", "running":
		return 2
	case "done", "idle":
		return 1
	default:
		return 0
	}
}

func mapStatus(state, kind string) manager.State {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "working", "running":
		return manager.StateWorking
	case "blocked", "waiting":
		if strings.EqualFold(strings.TrimSpace(kind), "question") {
			return manager.StateNeedsInput
		}
		return manager.StateNeedsApproval
	case "error", "failed":
		return manager.StateFailed
	case "exited", "closed":
		return manager.StateExited
	default:
		return manager.StateIdle
	}
}

func detectCreatedSessionID(line []byte) string {
	var raw struct {
		Type      string `json:"type"`
		SessionID string `json:"session_id"`
		Data      *struct {
			SessionID string `json:"session_id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return ""
	}
	if raw.Type != "session_created" {
		return ""
	}
	if raw.SessionID != "" {
		return raw.SessionID
	}
	if raw.Data != nil {
		return raw.Data.SessionID
	}
	return ""
}

func decodeRexEvent(endpoint string, line []byte) (manager.Event, bool) {
	var raw struct {
		Type    string               `json:"type"`
		Event   string               `json:"event"`
		BlockID string               `json:"block_id"`
		Session string               `json:"session"`
		ID      string               `json:"id"`
		State   string               `json:"state"`
		Kind    string               `json:"kind"`
		Msg     string               `json:"msg"`
		Record  *programStatusRecord `json:"record"`
		Payload *struct {
			BlockID  string               `json:"block_id"`
			ExitCode *int                 `json:"exit_code"`
			Error    string               `json:"error"`
			Record   *programStatusRecord `json:"record"`
		} `json:"payload"`
		Data *struct {
			BlockID  string               `json:"block_id"`
			ExitCode *int                 `json:"exit_code"`
			Error    string               `json:"error"`
			Record   *programStatusRecord `json:"record"`
		} `json:"data"`
		Status *programStatusRecord `json:"status"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return manager.Event{}, false
	}

	evType := strings.ToLower(strings.TrimSpace(raw.Type))
	if evType == "" {
		evType = strings.ToLower(strings.TrimSpace(raw.Event))
	}

	nativeID := raw.BlockID
	if nativeID == "" && raw.Data != nil {
		nativeID = raw.Data.BlockID
	}
	if nativeID == "" && raw.Payload != nil {
		nativeID = raw.Payload.BlockID
	}
	if nativeID == "" {
		return manager.Event{}, false
	}

	// Only forward block/program status or exit/close events; ignore layout/client noise.
	rec := raw.Record
	if rec == nil && raw.Data != nil {
		rec = raw.Data.Record
	}
	if rec == nil && raw.Payload != nil {
		rec = raw.Payload.Record
	}
	if rec == nil {
		rec = raw.Status
	}

	var exitCode *int
	exitErr := ""
	if raw.Data != nil {
		exitCode = raw.Data.ExitCode
		exitErr = raw.Data.Error
	}
	if exitCode == nil && raw.Payload != nil {
		exitCode = raw.Payload.ExitCode
		if exitErr == "" {
			exitErr = raw.Payload.Error
		}
	}

	switch {
	case strings.Contains(evType, "program_status_removed"):
		return manager.Event{
			Manager:   manager.KindRex,
			Endpoint:  endpoint,
			NativeID:  nativeID,
			Kind:      manager.EventStateChanged,
			State:     manager.StateIdle,
			Timestamp: time.Now().UTC(),
		}, true

	case strings.Contains(evType, "program_status") || rec != nil:
		stateStr, kindStr, msg, app := raw.State, raw.Kind, raw.Msg, ""
		if rec != nil {
			if rec.State != "" {
				stateStr = rec.State
			}
			if rec.Kind != "" {
				kindStr = rec.Kind
			}
			if rec.Msg != "" {
				msg = rec.Msg
			} else if rec.Title != "" {
				msg = rec.Title
			}
			app = rec.EffectiveApp
			if app == "" {
				app = rec.App
			}
		}
		workerKind := ""
		if app != "" {
			workerKind = worker.DetectFromCommand([]string{app})
		}
		return manager.Event{
			Manager:   manager.KindRex,
			Endpoint:  endpoint,
			NativeID:  nativeID,
			Kind:      manager.EventStateChanged,
			State:     mapStatus(stateStr, kindStr),
			Worker:    workerKind,
			Detail:    strings.TrimSpace(msg),
			Timestamp: time.Now().UTC(),
		}, true

	case strings.Contains(evType, "child_exited") || strings.Contains(evType, "block_closed") ||
		strings.Contains(evType, "block_removed"):
		st := manager.StateExited
		if exitCode != nil && *exitCode != 0 {
			st = manager.StateFailed
		}
		detail := strings.TrimSpace(exitErr)
		if detail == "" && exitCode != nil && *exitCode != 0 {
			detail = fmt.Sprintf("exit code %d", *exitCode)
		}
		return manager.Event{
			Manager:   manager.KindRex,
			Endpoint:  endpoint,
			NativeID:  nativeID,
			Kind:      manager.EventSessionExited,
			State:     st,
			ExitCode:  exitCode,
			Detail:    detail,
			Timestamp: time.Now().UTC(),
		}, true

	default:
		return manager.Event{}, false
	}
}

type whoamiResult struct {
	Endpoint   string `json:"endpoint"`
	InstanceID string `json:"instance_id"`
	RexVersion string `json:"rex_version"`
}

type rexWorkspaceSession struct {
	SessionID string `json:"session_id"`
	Label     string `json:"label"`
}

type rexBlock struct {
	BlockID     string `json:"block_id"`
	Label       string `json:"label"`
	CreatorName string `json:"creator_name"`
	Flavor      string `json:"flavor"`
	WindowID    string `json:"window_id"`
}

type runResult struct {
	BlockIDs []string `json:"block_ids"`
	WindowID string   `json:"window_id"`
}

type blockProcessResult struct {
	LastExit *struct {
		ExitCode int `json:"exit_code"`
	} `json:"last_exit"`
	Child      *processEntry `json:"child"`
	Foreground *processEntry `json:"foreground"`
}

type processEntry struct {
	Name  string `json:"name"`
	Argv0 string `json:"argv0"`
	Path  string `json:"path"`
	Cwd   string `json:"cwd"`
}

type programStatusRecord struct {
	ID           string `json:"id"`
	State        string `json:"state"`
	Kind         string `json:"kind"`
	App          string `json:"app"`
	EffectiveApp string `json:"effective_app"`
	Title        string `json:"title"`
	Msg          string `json:"msg"`
}
