// Package rex implements manager.Adapter for Superlogical Rex via its local CLI / Server API
// and OSC 7501 program-status event stream.
package rex

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/worker"
)

const defaultCallTimeout = 10 * time.Second

// Adapter drives a local Rex server through the rex CLI.
type Adapter struct {
	// Binary optionally overrides looking up "rex" in PATH.
	Binary string
	// Servers optionally lists explicit server addresses (e.g. "unix:///path/to/rex.sock").
	// When empty, checks $REX_SERVER and falls back to the default local server ("").
	Servers []string
	// CallTimeout limits single CLI invocations; defaults to 10s when zero.
	CallTimeout time.Duration
}

// Kind returns manager.KindRex.
func (a *Adapter) Kind() manager.Kind {
	return manager.KindRex
}

// Discover finds an installed rex binary and verifies reachable local server(s) without autostarting.
func (a *Adapter) Discover(ctx context.Context) ([]manager.Endpoint, error) {
	bin, err := a.binary()
	if err != nil {
		return nil, nil
	}
	servers := a.candidateServers()
	out := make([]manager.Endpoint, 0, len(servers))
	for _, srv := range servers {
		if _, err := a.runCmd(ctx, bin, srv, "ls", "--json"); err != nil {
			continue
		}
		addr := srv
		if addr == "" {
			addr = "default"
		}
		out = append(out, manager.Endpoint{
			Kind:    manager.KindRex,
			ID:      "rex:" + addr,
			Address: srv,
			Version: "cli",
		})
	}
	return out, nil
}

// ListSessions returns active Rex sessions via `rex ls --json`.
func (a *Adapter) ListSessions(ctx context.Context, ep manager.Endpoint) ([]manager.Session, error) {
	bin, err := a.binary()
	if err != nil {
		return nil, err
	}
	raw, err := a.runCmd(ctx, bin, ep.Address, "ls", "--json")
	if err != nil {
		return nil, err
	}
	items, err := parseSessionsJSON(raw)
	if err != nil {
		return nil, err
	}
	out := make([]manager.Session, 0, len(items))
	for _, item := range items {
		out = append(out, toSession(ep.Address, item))
	}
	return out, nil
}

// SpawnSession launches a new worker session via `rex run`.
func (a *Adapter) SpawnSession(ctx context.Context, ep manager.Endpoint, req manager.SpawnRequest) (manager.Session, error) {
	bin, err := a.binary()
	if err != nil {
		return manager.Session{}, err
	}
	args := []string{"run", "--json"}
	if req.Cwd != "" {
		args = append(args, "--cwd="+req.Cwd)
	}
	if req.Title != "" {
		args = append(args, "--name="+req.Title)
	}
	args = append(args, "--")
	args = append(args, req.Command...)

	raw, err := a.runCmd(ctx, bin, ep.Address, args...)
	if err != nil {
		return manager.Session{}, err
	}
	var created rexSession
	if err := json.Unmarshal(raw, &created); err != nil {
		return manager.Session{}, fmt.Errorf("parse rex run output: %w", err)
	}
	if created.ID == "" {
		return manager.Session{}, errors.New("rex run output missing session id")
	}
	sess := toSession(ep.Address, created)
	if sess.Worker == "generic" {
		sess.Worker = worker.DetectFromCommand(req.Command)
	}
	if sess.Cwd == "" {
		sess.Cwd = req.Cwd
	}
	if sess.Title == sess.NativeID && req.Title != "" {
		sess.Title = req.Title
	}
	return sess, nil
}

// SendInput sends text to a Rex session via `rex send`.
func (a *Adapter) SendInput(ctx context.Context, sess manager.Session, text string) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	_, err = a.runCmd(ctx, bin, sess.Endpoint, "send", "--", sess.NativeID, text)
	return err
}

// SendKeys sends key sequences to a Rex session via `rex send-key`.
func (a *Adapter) SendKeys(ctx context.Context, sess manager.Session, keys []string) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	args := append([]string{"send-key", "--", sess.NativeID}, keys...)
	_, err = a.runCmd(ctx, bin, sess.Endpoint, args...)
	return err
}

// Interrupt sends ctrl+c (or kills the session when force is true).
func (a *Adapter) Interrupt(ctx context.Context, sess manager.Session, force bool) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	if force {
		_, err = a.runCmd(ctx, bin, sess.Endpoint, "kill", "--", sess.NativeID)
		return err
	}
	_, err = a.runCmd(ctx, bin, sess.Endpoint, "send-key", "--", sess.NativeID, "ctrl+c")
	return err
}

// ReadScreen reads recent output from a Rex session via `rex capture`.
func (a *Adapter) ReadScreen(ctx context.Context, sess manager.Session, lines int) (manager.ScreenSnapshot, error) {
	if lines <= 0 {
		lines = 40
	}
	bin, err := a.binary()
	if err != nil {
		return manager.ScreenSnapshot{}, err
	}
	raw, err := a.runCmd(ctx, bin, sess.Endpoint, "capture", "--lines="+strconv.Itoa(lines), "--", sess.NativeID)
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

// Subscribe streams `rex events --json` NDJSON notifications until ctx is canceled.
func (a *Adapter) Subscribe(ctx context.Context, ep manager.Endpoint, onEvent func(manager.Event)) error {
	bin, err := a.binary()
	if err != nil {
		return err
	}
	args := baseArgs(ep.Address)
	args = append(args, "events", "--json")

	cmd := exec.CommandContext(ctx, bin, args...)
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
		if ev, ok := decodeRexEvent(ep.Address, scanner.Bytes()); ok {
			onEvent(ev)
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if scanErr != nil {
		return scanErr
	}
	if waitErr != nil {
		return waitErr
	}
	return errors.New("rex events stream ended")
}

func (a *Adapter) binary() (string, error) {
	if b := strings.TrimSpace(a.Binary); b != "" {
		return b, nil
	}
	return exec.LookPath("rex")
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
		args = append(args, "--server="+s)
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
		return nil, fmt.Errorf("rex %s: %w", strings.Join(subArgs, " "), err)
	}
	return out, nil
}

type rexSession struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Title   string   `json:"title"`
	Cwd     string   `json:"cwd"`
	Command []string `json:"command"`
	State   string   `json:"state"`
	Status  *struct {
		App   string `json:"app"`
		State string `json:"state"`
		Kind  string `json:"kind"`
		Msg   string `json:"msg"`
	} `json:"status"`
}

func parseSessionsJSON(raw []byte) ([]rexSession, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var list []rexSession
		if err := json.Unmarshal(raw, &list); err != nil {
			return nil, fmt.Errorf("decode rex ls array: %w", err)
		}
		return list, nil
	}
	var obj struct {
		Sessions []rexSession `json:"sessions"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return nil, fmt.Errorf("decode rex ls object: %w", err)
	}
	return obj.Sessions, nil
}

func toSession(endpoint string, s rexSession) manager.Session {
	title := strings.TrimSpace(s.Title)
	if title == "" {
		title = strings.TrimSpace(s.Name)
	}
	if title == "" {
		title = s.ID
	}

	workerKind := worker.DetectFromCommand(s.Command)
	if workerKind == "generic" && s.Status != nil && s.Status.App != "" {
		workerKind = worker.DetectFromCommand([]string{s.Status.App})
	}

	state := mapStatus(s.State, "")
	if s.Status != nil && s.Status.State != "" {
		state = mapStatus(s.Status.State, s.Status.Kind)
	}

	return manager.Session{
		Manager:   manager.KindRex,
		Endpoint:  endpoint,
		NativeID:  s.ID,
		Title:     title,
		Worker:    workerKind,
		Cwd:       s.Cwd,
		State:     state,
		AttachCmd: "rex attach " + s.ID,
		UpdatedAt: time.Now().UTC(),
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

func decodeRexEvent(endpoint string, line []byte) (manager.Event, bool) {
	var raw struct {
		Type    string `json:"type"`
		Event   string `json:"event"`
		Session string `json:"session"`
		ID      string `json:"id"`
		State   string `json:"state"`
		Kind    string `json:"kind"`
		Msg     string `json:"msg"`
		Status  *struct {
			State string `json:"state"`
			Kind  string `json:"kind"`
			Msg   string `json:"msg"`
		} `json:"status"`
	}
	if err := json.Unmarshal(line, &raw); err != nil {
		return manager.Event{}, false
	}
	nativeID := raw.Session
	if nativeID == "" {
		nativeID = raw.ID
	}
	if nativeID == "" {
		return manager.Event{}, false
	}

	evType := raw.Type
	if evType == "" {
		evType = raw.Event
	}
	stateStr, kindStr, msg := raw.State, raw.Kind, raw.Msg
	if raw.Status != nil {
		if raw.Status.State != "" {
			stateStr = raw.Status.State
		}
		if raw.Status.Kind != "" {
			kindStr = raw.Status.Kind
		}
		if raw.Status.Msg != "" {
			msg = raw.Status.Msg
		}
	}

	evKind := manager.EventStateChanged
	if strings.Contains(evType, "exit") || strings.Contains(evType, "destroy") || strings.Contains(evType, "close") {
		evKind = manager.EventSessionExited
		if stateStr == "" {
			stateStr = "exited"
		}
	}
	return manager.Event{
		Manager:   manager.KindRex,
		Endpoint:  endpoint,
		NativeID:  nativeID,
		Kind:      evKind,
		State:     mapStatus(stateStr, kindStr),
		Detail:    strings.TrimSpace(msg),
		Timestamp: time.Now().UTC(),
	}, true
}
