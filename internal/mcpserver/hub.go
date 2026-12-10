// Package mcpserver implements the bridge hub orchestrator and Streamable HTTP MCP server.
package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/samuelj1519/agent-bridge/internal/manager"
	"github.com/samuelj1519/agent-bridge/internal/store"
	"github.com/samuelj1519/agent-bridge/internal/worker"
)

const approvalHashLines = 25

// Signal is a real-time state notification emitted by Hub for watch waiters, SSE, and OS alerts.
type Signal struct {
	SessionID string        `json:"session_id"`
	TaskID    string        `json:"task_id,omitempty"`
	State     manager.State `json:"state"`
	Detail    string        `json:"detail,omitempty"`
}

// Hub coordinates the local SQLite store, manager adapters, and live event fan-out.
type Hub struct {
	store    *store.Store
	adapters map[manager.Kind]manager.Adapter

	mu           sync.Mutex
	waiters      map[int]chan Signal
	nextID       int
	subscribed   map[string]bool
	sessionLocks map[string]*sync.Mutex
}

// SubscribeSignals returns a channel that receives live Signals until the returned cancel function is called.
func (h *Hub) SubscribeSignals() (<-chan Signal, func()) {
	id, ch := h.addWaiter()
	return ch, func() { h.removeWaiter(id) }
}

// NewHub constructs a Hub backed by st and the given manager adapters.
func NewHub(st *store.Store, adapters ...manager.Adapter) *Hub {
	m := make(map[manager.Kind]manager.Adapter, len(adapters))
	for _, a := range adapters {
		if a != nil {
			m[a.Kind()] = a
		}
	}
	return &Hub{
		store:        st,
		adapters:     m,
		waiters:      make(map[int]chan Signal),
		subscribed:   make(map[string]bool),
		sessionLocks: make(map[string]*sync.Mutex),
	}
}

func (h *Hub) sessionLock(sessionID string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if l, ok := h.sessionLocks[sessionID]; ok {
		return l
	}
	l := &sync.Mutex{}
	h.sessionLocks[sessionID] = l
	return l
}

// StartSubscriptions discovers live managers, subscribes to their event streams,
// and periodically discovers newly started managers until ctx is canceled.
func (h *Hub) StartSubscriptions(ctx context.Context) int {
	started := h.subscribeDiscovered(ctx)
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.subscribeDiscovered(ctx)
			}
		}
	}()
	return started
}

func (h *Hub) subscribeDiscovered(ctx context.Context) int {
	started := 0
	for _, adapter := range h.adapters {
		eps, err := adapter.Discover(ctx)
		if err != nil {
			continue
		}
		for _, ep := range eps {
			if h.ensureSubscription(ctx, adapter, ep) {
				started++
			}
		}
	}
	return started
}

func (h *Hub) ensureSubscription(ctx context.Context, adapter manager.Adapter, ep manager.Endpoint) bool {
	if ctx == nil {
		return false
	}
	key := string(ep.Kind) + "|" + ep.Address
	h.mu.Lock()
	if h.subscribed[key] {
		h.mu.Unlock()
		return false
	}
	h.subscribed[key] = true
	h.mu.Unlock()

	go h.watchEndpoint(ctx, adapter, ep, key)
	return true
}

func (h *Hub) watchEndpoint(ctx context.Context, adapter manager.Adapter, ep manager.Endpoint, key string) {
	defer func() {
		h.mu.Lock()
		delete(h.subscribed, key)
		h.mu.Unlock()
	}()
	reconnecting := false
	for {
		if reconnecting {
			// Resync live sessions on reconnect so missed state transitions are recovered.
			if sessions, err := adapter.ListSessions(ctx, ep); err == nil {
				for _, ns := range sessions {
					_, _ = h.store.UpsertSession(ctx, store.Session{
						ID:              newID("s"),
						ManagerKind:     string(ns.Manager),
						ManagerEndpoint: ns.Endpoint,
						NativeID:        ns.NativeID,
						WorkerKind:      ns.Worker,
						Title:           ns.Title,
						Cwd:             ns.Cwd,
						State:           string(ns.State),
						AttachCmd:       ns.AttachCmd,
						UpdatedAt:       ns.UpdatedAt,
					})
				}
			}
		}
		err := adapter.Subscribe(ctx, ep, func(ev manager.Event) {
			h.handleManagerEvent(ctx, ev)
		})
		if ctx.Err() != nil {
			return
		}
		_ = err
		reconnecting = true
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (h *Hub) handleManagerEvent(ctx context.Context, ev manager.Event) {
	if ev.NativeID == "" {
		return
	}
	sess, err := h.store.UpsertSession(ctx, store.Session{
		ID:              newID("s"),
		ManagerKind:     string(ev.Manager),
		ManagerEndpoint: ev.Endpoint,
		NativeID:        ev.NativeID,
		State:           string(ev.State),
		AttachCmd:       defaultAttachCmd(ev.Manager, ev.NativeID),
		UpdatedAt:       ev.Timestamp,
	})
	if err != nil {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"state":  ev.State,
		"detail": ev.Detail,
	})
	_, _, _ = h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        string(ev.Kind),
		PayloadJSON: string(payload),
	})
	h.broadcast(Signal{
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     ev.State,
		Detail:    ev.Detail,
	})
}

func (h *Hub) broadcast(sig Signal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, ch := range h.waiters {
		select {
		case ch <- sig:
		default:
		}
	}
}

func (h *Hub) addWaiter() (int, chan Signal) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.nextID++
	id := h.nextID
	ch := make(chan Signal, 16)
	h.waiters[id] = ch
	return id, ch
}

func (h *Hub) removeWaiter(id int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.waiters, id)
}

// Sync refreshes live sessions from all reachable manager endpoints into SQLite.
func (h *Hub) Sync(ctx context.Context) ([]manager.Endpoint, error) {
	var allEndpoints []manager.Endpoint
	for _, adapter := range h.adapters {
		eps, err := adapter.Discover(ctx)
		if err != nil {
			continue
		}
		allEndpoints = append(allEndpoints, eps...)
		for _, ep := range eps {
			sessions, err := adapter.ListSessions(ctx, ep)
			if err != nil {
				continue
			}
			for _, ns := range sessions {
				_, _ = h.store.UpsertSession(ctx, store.Session{
					ID:              newID("s"),
					ManagerKind:     string(ns.Manager),
					ManagerEndpoint: ns.Endpoint,
					NativeID:        ns.NativeID,
					WorkerKind:      ns.Worker,
					Title:           ns.Title,
					Cwd:             ns.Cwd,
					State:           string(ns.State),
					AttachCmd:       ns.AttachCmd,
					UpdatedAt:       ns.UpdatedAt,
				})
			}
		}
	}
	return allEndpoints, nil
}

// StatusInput is the parameter struct for bridge_status.
type StatusInput struct {
	TaskID     string `json:"task_id,omitempty" jsonschema:"optional task ID filter"`
	OnlyAlerts bool   `json:"only_alerts,omitempty" jsonschema:"return only sessions needing approval, input, or attention"`
}

// TaskSummary is the compact task view returned to User Agents.
type TaskSummary struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	Goal           string `json:"goal"`
	WorkspaceDir   string `json:"workspace_dir"`
	Status         string `json:"status"`
	HandoffSummary string `json:"handoff_summary,omitempty"`
	LastUserAgent  string `json:"last_user_agent,omitempty"`
}

// SessionSummary is the compact session view returned to User Agents.
type SessionSummary struct {
	ID         string            `json:"id"`
	TaskID     string            `json:"task_id,omitempty"`
	Manager    string            `json:"manager"`
	NativeID   string            `json:"native_id"`
	Worker     string            `json:"worker"`
	Title      string            `json:"title"`
	Cwd        string            `json:"cwd,omitempty"`
	State      string            `json:"state"`
	ScreenHash string            `json:"screen_hash,omitempty"`
	AttachCmd  string            `json:"attach_cmd"`
	Alert      *worker.AlertCard `json:"alert,omitempty"`
}

// StatusOutput is returned by bridge_status.
type StatusOutput struct {
	Managers []string         `json:"managers"`
	Tasks    []TaskSummary    `json:"tasks"`
	Sessions []SessionSummary `json:"sessions"`
}

// Status syncs local managers and returns a compact fleet overview.
func (h *Hub) Status(ctx context.Context, in StatusInput) (StatusOutput, error) {
	eps, _ := h.Sync(ctx)
	managers := make([]string, 0, len(eps))
	for _, ep := range eps {
		managers = append(managers, fmt.Sprintf("%s@%s (%s)", ep.Kind, ep.Version, ep.Address))
	}

	tasks, err := h.store.ListTasks(ctx, false)
	if err != nil {
		return StatusOutput{}, err
	}
	taskViews := make([]TaskSummary, 0, len(tasks))
	for _, t := range tasks {
		if in.TaskID != "" && t.ID != in.TaskID {
			continue
		}
		taskViews = append(taskViews, TaskSummary{
			ID:             t.ID,
			Title:          t.Title,
			Goal:           t.Goal,
			WorkspaceDir:   t.WorkspaceDir,
			Status:         t.Status,
			HandoffSummary: t.HandoffSummary,
			LastUserAgent:  t.LastUserAgent,
		})
	}

	sessions, err := h.store.ListSessions(ctx, in.TaskID)
	if err != nil {
		return StatusOutput{}, err
	}
	sessViews := make([]SessionSummary, 0, len(sessions))
	for _, s := range sessions {
		st := manager.State(s.State)
		needsAttention := st == manager.StateNeedsApproval || st == manager.StateNeedsInput || st == manager.StateFailed
		if in.OnlyAlerts && !needsAttention {
			continue
		}
		view := toSessionSummary(s)
		if needsAttention {
			if adapter, ok := h.adapters[manager.Kind(s.ManagerKind)]; ok {
				if snap, err := adapter.ReadScreen(ctx, toManagerSession(s), approvalHashLines); err == nil {
					hash := canonicalScreenHash(snap.Text)
					view.ScreenHash = hash
					_ = h.store.UpdateSessionState(ctx, s.ID, s.State, hash)
					view.Alert = worker.ExtractAlert(st, snap.Text, nil, "")
				}
			}
		}
		sessViews = append(sessViews, view)
	}

	return StatusOutput{
		Managers: managers,
		Tasks:    taskViews,
		Sessions: sessViews,
	}, nil
}

// StartInput is the parameter struct for bridge_start.
type StartInput struct {
	Worker    string `json:"worker" jsonschema:"worker agent: codex, grok, or agy"`
	Cwd       string `json:"cwd" jsonschema:"absolute workspace directory"`
	Prompt    string `json:"prompt" jsonschema:"initial task instruction for the worker"`
	TaskID    string `json:"task_id,omitempty" jsonschema:"existing task ID to attach this session to"`
	Title     string `json:"title,omitempty" jsonschema:"short human title for the task/session"`
	Manager   string `json:"manager,omitempty" jsonschema:"optional manager kind (default: herdr-core)"`
	UserAgent string `json:"user_agent,omitempty" jsonschema:"optional caller label (codex, dsh, antigravity)"`
}

// StartOutput is returned by bridge_start.
type StartOutput struct {
	TaskID    string `json:"task_id"`
	SessionID string `json:"session_id"`
	Manager   string `json:"manager"`
	NativeID  string `json:"native_id"`
	Worker    string `json:"worker"`
	State     string `json:"state"`
	AttachCmd string `json:"attach_cmd"`
}

// Start creates or binds a task and launches a worker session through a discovered manager.
func (h *Hub) Start(ctx context.Context, in StartInput) (StartOutput, error) {
	if strings.TrimSpace(in.Cwd) == "" {
		return StartOutput{}, errors.New("cwd is required")
	}
	prof, err := worker.Lookup(in.Worker)
	if err != nil {
		return StartOutput{}, err
	}
	adapter, ep, err := h.pickManager(ctx, in.Manager)
	if err != nil {
		return StartOutput{}, err
	}

	taskID := strings.TrimSpace(in.TaskID)
	createdTask := false
	title := strings.TrimSpace(in.Title)
	if title == "" {
		title = summarizeTitle(in.Prompt, prof.DisplayName)
	}
	if taskID == "" {
		taskID = newID("task")
		_, err = h.store.CreateTask(ctx, store.Task{
			ID:            taskID,
			Title:         title,
			Goal:          strings.TrimSpace(in.Prompt),
			WorkspaceDir:  in.Cwd,
			LastUserAgent: strings.TrimSpace(in.UserAgent),
		})
		if err != nil {
			return StartOutput{}, err
		}
		createdTask = true
	} else if _, err := h.store.GetTask(ctx, taskID); err != nil {
		return StartOutput{}, fmt.Errorf("lookup task %s: %w", taskID, err)
	}

	spawned, err := adapter.SpawnSession(ctx, ep, manager.SpawnRequest{
		Cwd:     in.Cwd,
		Command: prof.LaunchCommand(in.Prompt),
		Title:   title,
		Labels: map[string]string{
			"bridge.task":   taskID,
			"bridge.worker": prof.Name,
		},
	})
	if err != nil {
		if createdTask {
			_ = h.store.DeleteTask(ctx, taskID)
		}
		return StartOutput{}, err
	}

	saved, err := h.store.UpsertSession(ctx, store.Session{
		ID:              newID("s"),
		TaskID:          taskID,
		ManagerKind:     string(spawned.Manager),
		ManagerEndpoint: spawned.Endpoint,
		NativeID:        spawned.NativeID,
		WorkerKind:      prof.Name,
		Title:           title,
		Cwd:             in.Cwd,
		State:           string(spawned.State),
		AttachCmd:       spawned.AttachCmd,
		UpdatedAt:       time.Now().UTC(),
	})
	if err != nil {
		return StartOutput{}, err
	}
	payload, _ := json.Marshal(map[string]any{"worker": prof.Name, "prompt": in.Prompt})
	_, _, _ = h.store.AppendEvent(ctx, store.Event{
		SessionID:   saved.ID,
		TaskID:      taskID,
		Kind:        "session_started",
		PayloadJSON: string(payload),
	})

	return StartOutput{
		TaskID:    taskID,
		SessionID: saved.ID,
		Manager:   saved.ManagerKind,
		NativeID:  saved.NativeID,
		Worker:    saved.WorkerKind,
		State:     saved.State,
		AttachCmd: saved.AttachCmd,
	}, nil
}

// SendInput is the parameter struct for bridge_send.
type SendInput struct {
	SessionID      string `json:"session_id" jsonschema:"target Bridge session ID"`
	Text           string `json:"text" jsonschema:"instruction or reply text to send"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"optional dedup key to prevent duplicate sends on retry"`
}

// SendOutput is returned by bridge_send.
type SendOutput struct {
	SessionID string `json:"session_id"`
	Sent      bool   `json:"sent"`
	Duplicate bool   `json:"duplicate,omitempty"`
	EventSeq  int64  `json:"event_seq"`
}

// Send delivers a follow-up prompt to an active session, refusing blind sends while blocked on approval.
func (h *Hub) Send(ctx context.Context, in SendInput) (SendOutput, error) {
	if strings.TrimSpace(in.Text) == "" {
		return SendOutput{}, errors.New("text is required")
	}
	sess, adapter, err := h.resolveSession(ctx, in.SessionID)
	if err != nil {
		return SendOutput{}, err
	}

	lock := h.sessionLock(sess.ID)
	lock.Lock()
	defer lock.Unlock()

	if fresh, getErr := h.store.GetSession(ctx, sess.ID); getErr == nil {
		sess = fresh
	}
	if manager.State(sess.State) == manager.StateNeedsApproval {
		return SendOutput{}, fmt.Errorf("session %s is waiting for approval; inspect and use bridge_approve instead of blind text", sess.ID)
	}

	scopedKey := ""
	if rawKey := strings.TrimSpace(in.IdempotencyKey); rawKey != "" {
		scopedKey = sess.ID + ":" + rawKey
	}
	payload, _ := json.Marshal(map[string]any{"text": in.Text})
	ev, dup, err := h.store.AppendEvent(ctx, store.Event{
		SessionID:      sess.ID,
		TaskID:         sess.TaskID,
		Kind:           "user_sent",
		PayloadJSON:    string(payload),
		IdempotencyKey: scopedKey,
	})
	if err != nil {
		return SendOutput{}, err
	}
	if dup {
		return SendOutput{SessionID: sess.ID, Sent: false, Duplicate: true, EventSeq: ev.Seq}, nil
	}

	if err := adapter.SendInput(ctx, toManagerSession(sess), in.Text); err != nil {
		if scopedKey != "" {
			_ = h.store.DeleteEvent(ctx, ev.Seq)
		}
		return SendOutput{}, err
	}
	return SendOutput{SessionID: sess.ID, Sent: true, EventSeq: ev.Seq}, nil
}

// ApproveInput is the parameter struct for bridge_approve.
type ApproveInput struct {
	SessionID          string   `json:"session_id" jsonschema:"target Bridge session ID"`
	Decision           string   `json:"decision" jsonschema:"approve_once, approve_session, deny, or custom_keys"`
	ExpectedScreenHash string   `json:"expected_screen_hash" jsonschema:"screen_hash observed before approving"`
	CustomKeys         []string `json:"custom_keys,omitempty" jsonschema:"explicit keys when decision is custom_keys"`
}

// ApproveOutput is returned by bridge_approve.
type ApproveOutput struct {
	SessionID   string   `json:"session_id"`
	Applied     bool     `json:"applied"`
	KeysSent    []string `json:"keys_sent,omitempty"`
	ScreenHash  string   `json:"screen_hash"`
	FreshScreen string   `json:"fresh_screen,omitempty"`
	AttachCmd   string   `json:"attach_cmd"`
}

// Approve verifies that the terminal screen has not changed before injecting approval keys.
func (h *Hub) Approve(ctx context.Context, in ApproveInput) (ApproveOutput, error) {
	if strings.TrimSpace(in.ExpectedScreenHash) == "" {
		return ApproveOutput{}, errors.New("expected_screen_hash is required to prevent blind approval")
	}
	sess, adapter, err := h.resolveSession(ctx, in.SessionID)
	if err != nil {
		return ApproveOutput{}, err
	}

	lock := h.sessionLock(sess.ID)
	lock.Lock()
	defer lock.Unlock()

	snap, err := adapter.ReadScreen(ctx, toManagerSession(sess), approvalHashLines)
	if err != nil {
		return ApproveOutput{}, err
	}
	hash := canonicalScreenHash(snap.Text)
	if hash != strings.TrimSpace(in.ExpectedScreenHash) {
		_ = h.store.UpdateSessionState(ctx, sess.ID, sess.State, hash)
		return ApproveOutput{
			SessionID:   sess.ID,
			Applied:     false,
			ScreenHash:  hash,
			FreshScreen: snap.Text,
			AttachCmd:   sess.AttachCmd,
		}, fmt.Errorf("%w: got %s, want %s", manager.ErrScreenChanged, hash, in.ExpectedScreenHash)
	}

	var keys []string
	if strings.EqualFold(strings.TrimSpace(in.Decision), "custom_keys") {
		if len(in.CustomKeys) == 0 {
			return ApproveOutput{}, errors.New("custom_keys must be non-empty when decision is custom_keys")
		}
		keys = in.CustomKeys
	} else {
		prof, err := worker.Lookup(sess.WorkerKind)
		if err != nil {
			prof = worker.Profile{Name: "generic"}
		}
		var ok bool
		keys, ok = worker.ResolveApprovalKeys(prof, in.Decision, snap.Text)
		if !ok {
			return ApproveOutput{
				SessionID:   sess.ID,
				Applied:     false,
				ScreenHash:  hash,
				FreshScreen: snap.Text,
				AttachCmd:   sess.AttachCmd,
			}, fmt.Errorf("cannot safely map decision %q to this screen; use custom_keys or attach natively (%s)", in.Decision, sess.AttachCmd)
		}
	}

	if err := adapter.SendKeys(ctx, toManagerSession(sess), keys); err != nil {
		return ApproveOutput{}, err
	}
	payload, _ := json.Marshal(map[string]any{"decision": in.Decision, "keys": keys, "screen_hash": hash})
	_, _, _ = h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        "approval_resolved",
		PayloadJSON: string(payload),
	})

	return ApproveOutput{
		SessionID:  sess.ID,
		Applied:    true,
		KeysSent:   keys,
		ScreenHash: hash,
		AttachCmd:  sess.AttachCmd,
	}, nil
}

// InspectInput is the parameter struct for bridge_inspect.
type InspectInput struct {
	SessionID   string `json:"session_id" jsonschema:"target Bridge session ID"`
	Lines       int    `json:"lines,omitempty" jsonschema:"cleaned tail lines to return (default 40)"`
	HandoffNote string `json:"handoff_note,omitempty" jsonschema:"optional concise progress summary saved to the task for seamless User Agent switching"`
	UserAgent   string `json:"user_agent,omitempty" jsonschema:"optional caller label when saving handoff_note"`
	Stop        bool   `json:"stop,omitempty" jsonschema:"interrupt the running worker session"`
	ForceKill   bool   `json:"force_kill,omitempty" jsonschema:"force-kill the terminal when stop is true"`
}

// InspectOutput is returned by bridge_inspect.
type InspectOutput struct {
	Session     SessionSummary    `json:"session"`
	Screen      string            `json:"screen"`
	ScreenHash  string            `json:"screen_hash"`
	Alert       *worker.AlertCard `json:"alert,omitempty"`
	HandoffNote string            `json:"handoff_note,omitempty"`
	Stopped     bool              `json:"stopped,omitempty"`
}

// Inspect reads cleaned screen output, optionally updates the task handoff summary or stops the worker.
func (h *Hub) Inspect(ctx context.Context, in InspectInput) (InspectOutput, error) {
	sess, adapter, err := h.resolveSession(ctx, in.SessionID)
	if err != nil {
		return InspectOutput{}, err
	}

	stopped := false
	if in.Stop {
		if err := adapter.Interrupt(ctx, toManagerSession(sess), in.ForceKill); err != nil {
			return InspectOutput{}, err
		}
		stopped = true
	}

	if note := strings.TrimSpace(in.HandoffNote); note != "" && sess.TaskID != "" {
		if err := h.store.UpdateTaskHandoff(ctx, sess.TaskID, note, strings.TrimSpace(in.UserAgent)); err != nil {
			return InspectOutput{}, err
		}
	}

	lines := in.Lines
	if lines <= 0 {
		lines = 40
	}
	readLines := lines
	if readLines < approvalHashLines {
		readLines = approvalHashLines
	}
	snap, err := adapter.ReadScreen(ctx, toManagerSession(sess), readLines)
	if err != nil {
		return InspectOutput{}, err
	}
	hash := canonicalScreenHash(snap.Text)
	_ = h.store.UpdateSessionState(ctx, sess.ID, sess.State, hash)

	displayScreen := worker.TailLines(snap.Text, lines)
	view := toSessionSummary(sess)
	view.ScreenHash = hash
	alert := worker.ExtractAlert(manager.State(sess.State), snap.Text, nil, "")
	view.Alert = alert

	return InspectOutput{
		Session:     view,
		Screen:      displayScreen,
		ScreenHash:  hash,
		Alert:       alert,
		HandoffNote: strings.TrimSpace(in.HandoffNote),
		Stopped:     stopped,
	}, nil
}

// WatchInput is the parameter struct for bridge_watch.
type WatchInput struct {
	SessionID  string `json:"session_id,omitempty" jsonschema:"optional Bridge session ID to watch"`
	TaskID     string `json:"task_id,omitempty" jsonschema:"optional task ID to watch"`
	TimeoutSec int    `json:"timeout_sec,omitempty" jsonschema:"max seconds to wait (default 30, max 120)"`
}

// WatchOutput is returned by bridge_watch when an actionable event arrives or timeout elapses.
type WatchOutput struct {
	TimedOut   bool              `json:"timed_out"`
	SessionID  string            `json:"session_id,omitempty"`
	TaskID     string            `json:"task_id,omitempty"`
	State      string            `json:"state,omitempty"`
	Detail     string            `json:"detail,omitempty"`
	ScreenHash string            `json:"screen_hash,omitempty"`
	AttachCmd  string            `json:"attach_cmd,omitempty"`
	Alert      *worker.AlertCard `json:"alert,omitempty"`
}

// HookEvent is an optional lightweight structured callback posted by worker hooks
// (e.g. Codex/Grok/Agy lifecycle hooks) to POST /hooks/event.
type HookEvent struct {
	SessionID string `json:"session_id,omitempty"`
	NativeID  string `json:"native_id,omitempty"`
	State     string `json:"state"`
	Detail    string `json:"detail,omitempty"`
}

// IngestHookEvent applies a structured worker hook update and wakes matching watchers.
func (h *Hub) IngestHookEvent(ctx context.Context, ev HookEvent) (string, error) {
	st := manager.State(strings.TrimSpace(ev.State))
	if !isValidState(st) {
		return "", fmt.Errorf("invalid state %q", ev.State)
	}

	var (
		sess store.Session
		err  error
	)
	if id := strings.TrimSpace(ev.SessionID); id != "" {
		sess, err = h.store.GetSession(ctx, id)
	} else if nativeID := strings.TrimSpace(ev.NativeID); nativeID != "" {
		sessions, listErr := h.store.ListSessions(ctx, "")
		if listErr != nil {
			return "", listErr
		}
		err = store.ErrNotFound
		for _, candidate := range sessions {
			if candidate.NativeID == nativeID {
				sess = candidate
				err = nil
				break
			}
		}
	} else {
		return "", errors.New("session_id or native_id is required")
	}
	if err != nil {
		return "", err
	}

	if err := h.store.UpdateSessionState(ctx, sess.ID, string(st), ""); err != nil {
		return "", err
	}
	payload, _ := json.Marshal(map[string]any{"source": "hook", "state": st, "detail": ev.Detail})
	_, _, _ = h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        "hook_" + string(st),
		PayloadJSON: string(payload),
	})
	h.broadcast(Signal{
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     st,
		Detail:    strings.TrimSpace(ev.Detail),
	})
	return sess.ID, nil
}

// Watch waits in real time for a matching session to enter needs_approval, needs_input, failed, idle, or exited.
func (h *Hub) Watch(ctx context.Context, in WatchInput) (WatchOutput, error) {
	// Register waiter BEFORE checking stored alerts so transitions during the check cannot be missed.
	waiterID, ch := h.addWaiter()
	defer h.removeWaiter(waiterID)

	if existing, ok := h.findImmediateAlert(ctx, in.SessionID, in.TaskID); ok {
		return existing, nil
	}

	timeout := time.Duration(in.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	if timeout > 120*time.Second {
		timeout = 120 * time.Second
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return WatchOutput{}, ctx.Err()
		case <-timer.C:
			return WatchOutput{TimedOut: true}, nil
		case sig := <-ch:
			if in.SessionID != "" && sig.SessionID != in.SessionID {
				continue
			}
			if in.TaskID != "" && sig.TaskID != in.TaskID {
				continue
			}
			if !isWatchWakeState(sig.State) {
				continue
			}
			return h.buildWatchOutput(ctx, sig), nil
		}
	}
}

func (h *Hub) findImmediateAlert(ctx context.Context, sessionID, taskID string) (WatchOutput, bool) {
	sessions, err := h.store.ListSessions(ctx, taskID)
	if err != nil {
		return WatchOutput{}, false
	}
	for _, s := range sessions {
		if sessionID != "" && s.ID != sessionID {
			continue
		}
		st := manager.State(s.State)
		if st == manager.StateNeedsApproval || st == manager.StateNeedsInput || st == manager.StateFailed {
			return h.buildWatchOutput(ctx, Signal{
				SessionID: s.ID,
				TaskID:    s.TaskID,
				State:     st,
			}), true
		}
	}
	return WatchOutput{}, false
}

func (h *Hub) buildWatchOutput(ctx context.Context, sig Signal) WatchOutput {
	out := WatchOutput{
		SessionID: sig.SessionID,
		TaskID:    sig.TaskID,
		State:     string(sig.State),
		Detail:    sig.Detail,
	}
	sess, adapter, err := h.resolveSession(ctx, sig.SessionID)
	if err != nil {
		return out
	}
	out.AttachCmd = sess.AttachCmd
	if snap, err := adapter.ReadScreen(ctx, toManagerSession(sess), approvalHashLines); err == nil {
		hash := canonicalScreenHash(snap.Text)
		out.ScreenHash = hash
		_ = h.store.UpdateSessionState(ctx, sess.ID, string(sig.State), hash)
		out.Alert = worker.ExtractAlert(sig.State, snap.Text, nil, sig.Detail)
	}
	return out
}

func canonicalScreenHash(text string) string {
	return manager.HashScreen(worker.TailLines(text, approvalHashLines))
}

func isValidState(st manager.State) bool {
	switch st {
	case manager.StateStarting, manager.StateWorking, manager.StateNeedsApproval,
		manager.StateNeedsInput, manager.StateIdle, manager.StateFailed, manager.StateExited:
		return true
	default:
		return false
	}
}

func isWatchWakeState(st manager.State) bool {
	switch st {
	case manager.StateNeedsApproval, manager.StateNeedsInput, manager.StateFailed, manager.StateIdle, manager.StateExited:
		return true
	default:
		return false
	}
}

func (h *Hub) pickManager(ctx context.Context, requested string) (manager.Adapter, manager.Endpoint, error) {
	preferred := []manager.Kind{manager.KindHerdrCore, manager.KindHerdr, manager.KindRex}
	if requested != "" {
		preferred = []manager.Kind{manager.Kind(strings.TrimSpace(requested))}
	}
	for _, kind := range preferred {
		adapter, ok := h.adapters[kind]
		if !ok {
			continue
		}
		eps, err := adapter.Discover(ctx)
		if err != nil || len(eps) == 0 {
			continue
		}
		return adapter, eps[0], nil
	}
	return nil, manager.Endpoint{}, errors.New("no running terminal manager discovered (is herdr-core running?)")
}

func (h *Hub) resolveSession(ctx context.Context, sessionID string) (store.Session, manager.Adapter, error) {
	sess, err := h.store.GetSession(ctx, strings.TrimSpace(sessionID))
	if err != nil {
		return store.Session{}, nil, fmt.Errorf("session %q: %w", sessionID, err)
	}
	adapter, ok := h.adapters[manager.Kind(sess.ManagerKind)]
	if !ok {
		return store.Session{}, nil, fmt.Errorf("no adapter registered for manager %q", sess.ManagerKind)
	}
	return sess, adapter, nil
}

func toManagerSession(s store.Session) manager.Session {
	return manager.Session{
		Manager:   manager.Kind(s.ManagerKind),
		Endpoint:  s.ManagerEndpoint,
		NativeID:  s.NativeID,
		Title:     s.Title,
		Worker:    s.WorkerKind,
		Cwd:       s.Cwd,
		State:     manager.State(s.State),
		AttachCmd: s.AttachCmd,
		UpdatedAt: s.UpdatedAt,
	}
}

func toSessionSummary(s store.Session) SessionSummary {
	return SessionSummary{
		ID:         s.ID,
		TaskID:     s.TaskID,
		Manager:    s.ManagerKind,
		NativeID:   s.NativeID,
		Worker:     s.WorkerKind,
		Title:      s.Title,
		Cwd:        s.Cwd,
		State:      s.State,
		ScreenHash: s.ScreenHash,
		AttachCmd:  s.AttachCmd,
	}
}

func defaultAttachCmd(kind manager.Kind, nativeID string) string {
	switch kind {
	case manager.KindHerdrCore:
		return "hc attach " + nativeID
	case manager.KindHerdr:
		return "herdr pane focus " + nativeID
	case manager.KindRex:
		return "rex attach " + nativeID
	default:
		return nativeID
	}
}

func summarizeTitle(prompt, fallback string) string {
	line := strings.TrimSpace(strings.Split(strings.TrimSpace(prompt), "\n")[0])
	if line == "" {
		return fallback
	}
	runes := []rune(line)
	if len(runes) > 48 {
		return string(runes[:48]) + "..."
	}
	return line
}

func newID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}
