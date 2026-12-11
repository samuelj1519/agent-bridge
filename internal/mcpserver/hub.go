// Package mcpserver implements the bridge hub orchestrator and Streamable HTTP MCP server.
package mcpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	Seq       int64         `json:"seq,omitempty"`
	SessionID string        `json:"session_id,omitempty"`
	TaskID    string        `json:"task_id,omitempty"`
	State     manager.State `json:"state"`
	ExitCode  *int          `json:"exit_code,omitempty"`
	Detail    string        `json:"detail,omitempty"`
	Progress  string        `json:"progress,omitempty"`
}

type approvalGraceEntry struct {
	until      time.Time
	screenHash string
}

// Hub coordinates the local SQLite store, manager adapters, and live event fan-out.
type Hub struct {
	store    *store.Store
	adapters map[manager.Kind]manager.Adapter

	mu                sync.Mutex
	waiters           map[int]chan Signal
	nextID            int
	subscribed        map[string]bool
	sessionLocks      map[string]*sync.Mutex
	taskLocks         map[string]*sync.Mutex
	progressBySession map[string]string
	approvalGrace     map[string]approvalGraceEntry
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
		store:             st,
		adapters:          m,
		waiters:           make(map[int]chan Signal),
		subscribed:        make(map[string]bool),
		sessionLocks:      make(map[string]*sync.Mutex),
		taskLocks:         make(map[string]*sync.Mutex),
		progressBySession: make(map[string]string),
		approvalGrace:     make(map[string]approvalGraceEntry),
	}
}

func nativeSessionKey(kind manager.Kind, endpoint, nativeID string) string {
	return string(kind) + "|" + endpoint + "|" + nativeID
}

func (h *Hub) setApprovalGrace(kind manager.Kind, endpoint, nativeID, screenHash string) {
	key := nativeSessionKey(kind, endpoint, nativeID)
	h.mu.Lock()
	h.approvalGrace[key] = approvalGraceEntry{
		until:      time.Now().UTC().Add(3 * time.Second),
		screenHash: screenHash,
	}
	h.mu.Unlock()
}

func (h *Hub) clearApprovalGrace(kind manager.Kind, endpoint, nativeID string) {
	key := nativeSessionKey(kind, endpoint, nativeID)
	h.mu.Lock()
	delete(h.approvalGrace, key)
	h.mu.Unlock()
}

// suppressStaleApproval checks whether an incoming needs_approval state immediately after
// Hub.Approve is still the same already-approved prompt waiting for the backend to settle.
func (h *Hub) suppressStaleApproval(ctx context.Context, adapter manager.Adapter, ns manager.Session) bool {
	key := nativeSessionKey(ns.Manager, ns.Endpoint, ns.NativeID)
	h.mu.Lock()
	entry, ok := h.approvalGrace[key]
	if ok && time.Now().UTC().After(entry.until) {
		delete(h.approvalGrace, key)
		ok = false
	}
	h.mu.Unlock()
	if !ok {
		return false
	}
	if adapter != nil {
		if snap, err := adapter.ReadScreen(ctx, ns, approvalHashLines); err == nil {
			if canonicalScreenHash(snap.Text) != entry.screenHash {
				// Terminal moved to a genuinely new approval prompt — stop suppressing immediately.
				h.clearApprovalGrace(ns.Manager, ns.Endpoint, ns.NativeID)
				return false
			}
		}
	}
	return true
}

func (h *Hub) setSessionProgress(sessionID, progress string) {
	p := strings.TrimSpace(progress)
	if sessionID == "" || p == "" {
		return
	}
	h.mu.Lock()
	h.progressBySession[sessionID] = p
	h.mu.Unlock()
}

func (h *Hub) getSessionProgress(sessionID string) string {
	h.mu.Lock()
	p := h.progressBySession[sessionID]
	h.mu.Unlock()
	return p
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
	_ = h.store.PruneOldRecords(ctx, time.Now().UTC().Add(-7*24*time.Hour))
	started := h.subscribeDiscovered(ctx)
	go func() {
		discoverTicker := time.NewTicker(15 * time.Second)
		pruneTicker := time.NewTicker(1 * time.Hour)
		defer discoverTicker.Stop()
		defer pruneTicker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-discoverTicker.C:
				h.subscribeDiscovered(ctx)
			case <-pruneTicker.C:
				_ = h.store.PruneOldRecords(ctx, time.Now().UTC().Add(-7*24*time.Hour))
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
	for {
		// Sync live sessions on both initial connect and reconnect so pre-existing
		// panes are discovered and vanished sessions reconcile to exited.
		h.syncEndpoint(ctx, adapter, ep)
		err := adapter.Subscribe(ctx, ep, func(ev manager.Event) {
			h.handleManagerEvent(ctx, ev)
		})
		if ctx.Err() != nil {
			return
		}
		_ = err
		select {
		case <-ctx.Done():
			return
		case <-time.After(2 * time.Second):
		}
	}
}

func (h *Hub) syncEndpoint(ctx context.Context, adapter manager.Adapter, ep manager.Endpoint) {
	snapshotAt := time.Now().UTC()
	sessions, err := adapter.ListSessions(ctx, ep)
	if err != nil {
		return
	}
	live := make(map[string]bool, len(sessions))
	for _, ns := range sessions {
		live[ns.NativeID] = true
		state := ns.State
		if state == manager.StateNeedsApproval {
			if h.suppressStaleApproval(ctx, adapter, ns) {
				state = manager.StateWorking
			}
		} else {
			h.clearApprovalGrace(ns.Manager, ns.Endpoint, ns.NativeID)
		}
		_, _ = h.store.UpsertSession(ctx, store.Session{
			ID:              newID("s"),
			ManagerKind:     string(ns.Manager),
			ManagerEndpoint: ns.Endpoint,
			NativeID:        ns.NativeID,
			WorkerKind:      ns.Worker,
			Title:           ns.Title,
			Cwd:             ns.Cwd,
			State:           string(state),
			AttachCmd:       ns.AttachCmd,
			UpdatedAt:       ns.UpdatedAt,
		})
	}
	_ = h.store.MarkMissingSessionsExited(ctx, string(ep.Kind), ep.Address, live, snapshotAt)
}

func (h *Hub) handleManagerEvent(ctx context.Context, ev manager.Event) {
	if ev.NativeID == "" {
		return
	}
	if ev.State == manager.StateNeedsApproval {
		adapter := h.adapters[ev.Manager]
		if h.suppressStaleApproval(ctx, adapter, manager.Session{
			Manager:  ev.Manager,
			Endpoint: ev.Endpoint,
			NativeID: ev.NativeID,
		}) {
			return
		}
	} else if ev.State != "" {
		h.clearApprovalGrace(ev.Manager, ev.Endpoint, ev.NativeID)
	}
	prev, prevErr := h.store.GetSessionByNative(ctx, string(ev.Manager), ev.Endpoint, ev.NativeID)
	sess, err := h.store.UpsertSession(ctx, store.Session{
		ID:              newID("s"),
		ManagerKind:     string(ev.Manager),
		ManagerEndpoint: ev.Endpoint,
		NativeID:        ev.NativeID,
		WorkerKind:      ev.Worker,
		Title:           ev.Title,
		Cwd:             ev.Cwd,
		State:           string(ev.State),
		AttachCmd:       defaultAttachCmd(ev.Manager, ev.Endpoint, ev.NativeID),
		UpdatedAt:       ev.Timestamp,
	})
	if err != nil {
		return
	}
	if prevErr == nil && prev.State == string(ev.State) && strings.TrimSpace(ev.Detail) == "" && ev.Kind == manager.EventStateChanged {
		return
	}
	payloadMap := map[string]any{
		"state":  ev.State,
		"detail": ev.Detail,
	}
	if ev.ExitCode != nil {
		payloadMap["exit_code"] = *ev.ExitCode
	}
	payload, _ := json.Marshal(payloadMap)
	storedEv, _, _ := h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        string(ev.Kind),
		PayloadJSON: string(payload),
	})
	if detail := strings.TrimSpace(ev.Detail); detail != "" {
		h.setSessionProgress(sess.ID, detail)
	}
	h.broadcast(Signal{
		Seq:       storedEv.Seq,
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     ev.State,
		ExitCode:  ev.ExitCode,
		Detail:    ev.Detail,
		Progress:  h.getSessionProgress(sess.ID),
	})
}

// MaxEventSeq returns the latest persisted event sequence number (0 if empty).
func (h *Hub) MaxEventSeq(ctx context.Context) (int64, error) {
	return h.store.MaxEventSeq(ctx)
}

// ReplaySignalsSince reconstructs recent Signals persisted after afterSeq for SSE Last-Event-ID recovery.
func (h *Hub) ReplaySignalsSince(ctx context.Context, afterSeq int64, limit int) ([]Signal, error) {
	if limit <= 0 {
		limit = 50
	}
	events, err := h.store.ListEventsSince(ctx, afterSeq, limit)
	if err != nil {
		return nil, err
	}
	out := make([]Signal, 0, len(events))
	for _, ev := range events {
		if ev.SessionID == "" {
			continue
		}
		var body struct {
			State    string `json:"state"`
			Detail   string `json:"detail"`
			Decision string `json:"decision"`
			ExitCode *int   `json:"exit_code"`
		}
		_ = json.Unmarshal([]byte(ev.PayloadJSON), &body)
		st := manager.State(strings.TrimSpace(body.State))
		detail := strings.TrimSpace(body.Detail)
		if st == "" {
			switch ev.Kind {
			case "session_started":
				st = manager.StateStarting
			case "approval_resolved":
				st = manager.StateWorking
				if detail == "" {
					detail = strings.TrimSpace(body.Decision)
				}
			default:
				continue
			}
		}
		out = append(out, Signal{
			Seq:       ev.Seq,
			SessionID: ev.SessionID,
			TaskID:    ev.TaskID,
			State:     st,
			ExitCode:  body.ExitCode,
			Detail:    detail,
			Progress:  h.getSessionProgress(ev.SessionID),
		})
	}
	return out, nil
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
	ch := make(chan Signal, 128)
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
			h.syncEndpoint(ctx, adapter, ep)
		}
	}
	return allEndpoints, nil
}

// StatusInput is the parameter struct for bridge_status.
type StatusInput struct {
	TaskID          string `json:"task_id,omitempty" jsonschema:"task ID filter"`
	OnlyAlerts      bool   `json:"only_alerts,omitempty" jsonschema:"alerts only"`
	IncludeDone     bool   `json:"-"`
	IncludeProgress bool   `json:"-"`
}

// TaskSummary is the compact task view returned to User Agents.
type TaskSummary struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Goal           string     `json:"goal"`
	WorkspaceDir   string     `json:"workspace_dir"`
	Status         string     `json:"status"`
	HandoffSummary string     `json:"handoff_summary,omitempty"`
	LastUserAgent  string     `json:"last_user_agent,omitempty"`
	PlanNodes      []PlanNode `json:"plan_nodes,omitempty"`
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
	Progress   string            `json:"progress,omitempty"`
	UpdatedAt  int64             `json:"updated_at,omitempty"`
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
		loc := ep.Address
		if loc == "" {
			loc = ep.ID
		}
		if loc == "" {
			loc = "default"
		}
		managers = append(managers, fmt.Sprintf("%s@%s (%s)", ep.Kind, ep.Version, loc))
	}

	tasks, err := h.store.ListTasks(ctx, in.IncludeDone)
	if err != nil {
		return StatusOutput{}, err
	}
	visibleTaskIDs := make(map[string]bool, len(tasks))
	taskViews := make([]TaskSummary, 0, len(tasks))
	for _, t := range tasks {
		visibleTaskIDs[t.ID] = true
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
			PlanNodes:      decodePlanJSON(t.PlanJSON),
		})
	}

	sessions, err := h.store.ListSessions(ctx, in.TaskID)
	if err != nil {
		return StatusOutput{}, err
	}

	// When IncludeDone is false and no specific TaskID is requested, hide stale tasks
	// whose sessions have all exited more than 2 hours ago so old history doesn't clutter the workspace.
	if !in.IncludeDone && in.TaskID == "" {
		hasLiveOrRecent := make(map[string]bool)
		hasAnySession := make(map[string]bool)
		for _, s := range sessions {
			if s.TaskID == "" {
				continue
			}
			hasAnySession[s.TaskID] = true
			if manager.State(s.State) != manager.StateExited || time.Since(s.UpdatedAt) <= 2*time.Hour {
				hasLiveOrRecent[s.TaskID] = true
			}
		}
		filteredTasks := make([]TaskSummary, 0, len(taskViews))
		for _, tv := range taskViews {
			if hasAnySession[tv.ID] && !hasLiveOrRecent[tv.ID] {
				delete(visibleTaskIDs, tv.ID)
				continue
			}
			filteredTasks = append(filteredTasks, tv)
		}
		taskViews = filteredTasks
	}

	sessViews := make([]SessionSummary, 0, len(sessions))
	for _, s := range sessions {
		st := manager.State(s.State)
		if in.TaskID == "" {
			if s.TaskID != "" && !visibleTaskIDs[s.TaskID] {
				continue
			}
			if !in.IncludeDone && s.TaskID == "" && st == manager.StateExited && time.Since(s.UpdatedAt) > 2*time.Hour {
				continue
			}
		}
		needsAttention := st == manager.StateNeedsApproval || st == manager.StateNeedsInput || st == manager.StateFailed
		if in.OnlyAlerts && !needsAttention {
			continue
		}
		view := toSessionSummary(s)
		view.Progress = h.getSessionProgress(s.ID)
		if needsAttention {
			if adapter, ok := h.adapters[manager.Kind(s.ManagerKind)]; ok {
				if snap, err := adapter.ReadScreen(ctx, toManagerSession(s), approvalHashLines); err == nil {
					hash := canonicalScreenHash(snap.Text)
					view.ScreenHash = hash
					_ = h.store.UpdateSessionScreenHash(ctx, s.ID, hash)
					view.Alert = worker.ExtractAlert(st, snap.Text, nil, "")
					if p := worker.ExtractProgressLine(snap.Text); p != "" {
						h.setSessionProgress(s.ID, p)
						view.Progress = p
					}
				} else {
					view.Alert = worker.ExtractAlert(st, "", nil, "")
				}
			}
		} else if in.IncludeProgress && (st == manager.StateWorking || st == manager.StateStarting || st == manager.StateIdle) {
			if adapter, ok := h.adapters[manager.Kind(s.ManagerKind)]; ok {
				if snap, err := adapter.ReadScreen(ctx, toManagerSession(s), approvalHashLines); err == nil {
					if p := worker.ExtractProgressLine(snap.Text); p != "" {
						h.setSessionProgress(s.ID, p)
						view.Progress = p
					}
					// Screen-assisted interactive prompt detection (catches startup trust / OAuth /
					// approval menus even when herdr/rex still report idle or working).
					if detectedState, detectedAlert := worker.DetectInteractiveState(snap.Text); detectedState != "" {
						ns := toManagerSession(s)
						if detectedState != manager.StateNeedsApproval || !h.suppressStaleApproval(ctx, adapter, ns) {
							hash := canonicalScreenHash(snap.Text)
							view.State = string(detectedState)
							view.ScreenHash = hash
							view.Alert = detectedAlert
							_ = h.store.UpdateSessionScreenHash(ctx, s.ID, hash)
						}
					}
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
	Worker    string `json:"worker" jsonschema:"codex, grok, or agy"`
	Cwd       string `json:"cwd" jsonschema:"absolute workspace dir"`
	Prompt    string `json:"prompt" jsonschema:"initial instruction"`
	TaskID    string `json:"task_id,omitempty" jsonschema:"existing task ID"`
	Title     string `json:"title,omitempty" jsonschema:"short title"`
	Manager   string `json:"manager,omitempty" jsonschema:"herdr-core, herdr, or rex"`
	UserAgent string `json:"user_agent,omitempty" jsonschema:"caller label"`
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
	cwd, err := normalizeCwd(in.Cwd)
	if err != nil {
		return StartOutput{}, err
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
			WorkspaceDir:  cwd,
			LastUserAgent: strings.TrimSpace(in.UserAgent),
		})
		if err != nil {
			return StartOutput{}, err
		}
		createdTask = true
	} else if _, err := h.store.GetTask(ctx, taskID); err != nil {
		return StartOutput{}, fmt.Errorf("lookup task %s: %w", taskID, err)
	}

	spawnStartedAt := time.Now().UTC()
	spawned, err := adapter.SpawnSession(ctx, ep, manager.SpawnRequest{
		Cwd:     cwd,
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

	// Preserve fast live subscription state (e.g., immediate approval prompt or crash)
	// that arrived during this SpawnSession call, ignoring any stale prior row with a recycled native_id.
	stateToSave := spawned.State
	if existing, getErr := h.store.GetSessionByNative(ctx, string(spawned.Manager), spawned.Endpoint, spawned.NativeID); getErr == nil {
		existingState := manager.State(existing.State)
		if !existing.UpdatedAt.Before(spawnStartedAt) && isHigherPriorityStartState(existingState) && !isHigherPriorityStartState(spawned.State) {
			stateToSave = existingState
		}
	}

	saved, err := h.store.UpsertSession(ctx, store.Session{
		ID:              newID("s"),
		TaskID:          taskID,
		ManagerKind:     string(spawned.Manager),
		ManagerEndpoint: spawned.Endpoint,
		NativeID:        spawned.NativeID,
		WorkerKind:      prof.Name,
		Title:           title,
		Cwd:             cwd,
		State:           string(stateToSave),
		AttachCmd:       spawned.AttachCmd,
		UpdatedAt:       time.Now().UTC(),
	})
	if err != nil {
		return StartOutput{}, err
	}
	payload, _ := json.Marshal(map[string]any{"worker": prof.Name, "prompt": in.Prompt})
	startEv, _, _ := h.store.AppendEvent(ctx, store.Event{
		SessionID:   saved.ID,
		TaskID:      taskID,
		Kind:        "session_started",
		PayloadJSON: string(payload),
	})
	h.setSessionProgress(saved.ID, summarizeTitle(in.Prompt, prof.DisplayName))
	h.broadcast(Signal{
		Seq:       startEv.Seq,
		SessionID: saved.ID,
		TaskID:    taskID,
		State:     stateToSave,
		Progress:  h.getSessionProgress(saved.ID),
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

func normalizeCwd(raw string) (string, error) {
	cwd := strings.TrimSpace(raw)
	if cwd == "" {
		return "", errors.New("cwd is required")
	}
	if cwd == "~" || strings.HasPrefix(cwd, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("expand ~ in cwd: %w", err)
		}
		if cwd == "~" {
			cwd = home
		} else {
			cwd = filepath.Join(home, cwd[2:])
		}
	}
	if !filepath.IsAbs(cwd) {
		return "", fmt.Errorf("cwd %q must be an absolute directory path", raw)
	}
	return filepath.Clean(cwd), nil
}

func isHigherPriorityStartState(st manager.State) bool {
	switch st {
	case manager.StateNeedsApproval, manager.StateNeedsInput, manager.StateFailed, manager.StateExited:
		return true
	default:
		return false
	}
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
		UpdatedAt:  s.UpdatedAt.UnixMilli(),
		ScreenHash: s.ScreenHash,
		AttachCmd:  s.AttachCmd,
	}
}

func (h *Hub) sessionTimeline(ctx context.Context, sessionID string, limit int) []TimelineEntry {
	events, err := h.store.ListSessionEvents(ctx, sessionID, limit)
	if err != nil || len(events) == 0 {
		return nil
	}
	out := make([]TimelineEntry, 0, len(events))
	for _, ev := range events {
		out = append(out, TimelineEntry{
			Seq:       ev.Seq,
			Kind:      ev.Kind,
			Summary:   summarizeTimelineEvent(ev),
			CreatedAt: ev.CreatedAt.UnixMilli(),
		})
	}
	return out
}

func summarizeTimelineEvent(ev store.Event) string {
	var m map[string]any
	_ = json.Unmarshal([]byte(ev.PayloadJSON), &m)
	str := func(k string) string {
		if v, ok := m[k].(string); ok {
			return strings.TrimSpace(v)
		}
		return ""
	}
	switch ev.Kind {
	case "session_started":
		return summarizeTitle(str("prompt"), "started "+str("worker"))
	case "user_sent":
		return "sent: " + summarizeTitle(str("text"), "(message)")
	case "approval_resolved":
		return "approval: " + str("decision")
	default:
		st := str("state")
		dt := str("detail")
		if dt != "" && st != "" {
			return st + " — " + summarizeTitle(dt, dt)
		}
		if dt != "" {
			return summarizeTitle(dt, dt)
		}
		if st != "" {
			return st
		}
		return ev.Kind
	}
}

func defaultAttachCmd(kind manager.Kind, endpoint, nativeID string) string {
	switch kind {
	case manager.KindHerdrCore:
		return "hc attach " + nativeID
	case manager.KindHerdr:
		return "herdr pane focus " + nativeID
	case manager.KindRex:
		if s := strings.TrimSpace(endpoint); s != "" {
			return fmt.Sprintf("rex -S %s focus %s", s, nativeID)
		}
		return "rex focus " + nativeID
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
