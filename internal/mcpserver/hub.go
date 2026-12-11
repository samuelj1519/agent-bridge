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

// SendInput is the parameter struct for bridge_send.
type SendInput struct {
	SessionID      string `json:"session_id" jsonschema:"session ID"`
	Text           string `json:"text" jsonschema:"instruction text"`
	IdempotencyKey string `json:"idempotency_key,omitempty" jsonschema:"dedup key"`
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
	h.broadcast(Signal{
		Seq:       ev.Seq,
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     manager.State(sess.State),
		Detail:    truncateRunes(strings.TrimSpace(in.Text), 120),
	})
	return SendOutput{SessionID: sess.ID, Sent: true, EventSeq: ev.Seq}, nil
}

// ApproveInput is the parameter struct for bridge_approve.
type ApproveInput struct {
	SessionID          string   `json:"session_id" jsonschema:"session ID"`
	Decision           string   `json:"decision" jsonschema:"approve_once, approve_session, deny, or custom_keys"`
	ExpectedScreenHash string   `json:"expected_screen_hash" jsonschema:"observed screen_hash"`
	CustomKeys         []string `json:"custom_keys,omitempty" jsonschema:"keys for custom_keys"`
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
	// Optimistically transition out of needs_approval and record a brief grace window
	// so an immediate Status()/Sync() poll does not flip state back to needs_approval
	// before the backend finishes processing the injected approval keys.
	h.setApprovalGrace(manager.Kind(sess.ManagerKind), sess.ManagerEndpoint, sess.NativeID, hash)
	_ = h.store.UpdateSessionState(ctx, sess.ID, string(manager.StateWorking), "")
	payload, _ := json.Marshal(map[string]any{"decision": in.Decision, "keys": keys, "screen_hash": hash})
	approveEv, _, _ := h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        "approval_resolved",
		PayloadJSON: string(payload),
	})
	h.setSessionProgress(sess.ID, "approved ("+in.Decision+")")
	h.broadcast(Signal{
		Seq:       approveEv.Seq,
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     manager.StateWorking,
		Detail:    in.Decision,
		Progress:  h.getSessionProgress(sess.ID),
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
	SessionID   string      `json:"session_id" jsonschema:"session ID"`
	Lines       int         `json:"lines,omitempty" jsonschema:"tail lines (default 40)"`
	HandoffNote string      `json:"handoff_note,omitempty" jsonschema:"task handoff note"`
	TaskStatus  string      `json:"task_status,omitempty" jsonschema:"active, paused, or done"`
	UserAgent   string      `json:"user_agent,omitempty" jsonschema:"caller label"`
	Stop        bool        `json:"stop,omitempty" jsonschema:"interrupt worker"`
	ForceKill   bool        `json:"force_kill,omitempty" jsonschema:"force-kill when stop=true"`
	PlanNodes   *[]PlanNode `json:"plan_nodes,omitempty" jsonschema:"optional task DAG nodes"`
}

// TimelineEntry is a compact milestone record for a session's activity stream.
type TimelineEntry struct {
	Seq       int64  `json:"seq"`
	Kind      string `json:"kind"`
	Summary   string `json:"summary"`
	CreatedAt int64  `json:"created_at"`
}

// InspectOutput is returned by bridge_inspect.
type InspectOutput struct {
	Session     SessionSummary    `json:"session"`
	Screen      string            `json:"screen"`
	ScreenHash  string            `json:"screen_hash"`
	Alert       *worker.AlertCard `json:"alert,omitempty"`
	Timeline    []TimelineEntry   `json:"timeline,omitempty"`
	HandoffNote string            `json:"handoff_note,omitempty"`
	TaskStatus  string            `json:"task_status,omitempty"`
	Stopped     bool              `json:"stopped,omitempty"`
}

// SetTaskStatus validates and updates a task's status (active, paused, or done).
func (h *Hub) SetTaskStatus(ctx context.Context, taskID, status string) error {
	norm := strings.ToLower(strings.TrimSpace(status))
	switch norm {
	case "active", "paused", "done":
	default:
		return fmt.Errorf("invalid task_status %q (must be active, paused, or done)", status)
	}
	return h.store.UpdateTaskStatus(ctx, strings.TrimSpace(taskID), norm)
}

// InspectScreenOutput extends InspectOutput with HUD-only ANSI render fields
// without altering the MCP bridge_inspect JSON schema.
type InspectScreenOutput struct {
	InspectOutput
	ANSIScreen string `json:"ansi_screen,omitempty"`
	ANSI       bool   `json:"ansi,omitempty"`
	RenderHash string `json:"render_hash,omitempty"`
}

// InspectBatchInput is the HUD-only batch screen polling request.
type InspectBatchInput struct {
	SessionIDs  []string          `json:"session_ids"`
	Lines       int               `json:"lines,omitempty"`
	ANSI        bool              `json:"ansi,omitempty"`
	KnownHashes map[string]string `json:"known_hashes,omitempty"`
}

// InspectBatchItem holds one session's result inside InspectBatchOutput.
type InspectBatchItem struct {
	SessionID  string            `json:"session_id"`
	State      string            `json:"state,omitempty"`
	Progress   string            `json:"progress,omitempty"`
	ScreenHash string            `json:"screen_hash,omitempty"`
	RenderHash string            `json:"render_hash,omitempty"`
	Unchanged  bool              `json:"unchanged,omitempty"`
	ANSI       bool              `json:"ansi,omitempty"`
	Screen     string            `json:"screen,omitempty"`
	ANSIScreen string            `json:"ansi_screen,omitempty"`
	Alert      *worker.AlertCard `json:"alert,omitempty"`
	Error      string            `json:"error,omitempty"`
}

// InspectBatchOutput is returned by POST /api/inspect/batch.
type InspectBatchOutput struct {
	Items []InspectBatchItem `json:"items"`
}

const (
	maxBatchInspectSessions = 8
	maxBatchInspectWorkers  = 4
	batchInspectItemTimeout = 2 * time.Second
)

func computeRenderHash(isANSI bool, lines int, plainScreen, ansiScreen string) string {
	payload := plainScreen
	if isANSI {
		payload = ansiScreen
	}
	return manager.HashScreen(fmt.Sprintf("%t:%d\n%s", isANSI, lines, payload))
}

// Inspect reads cleaned screen output, optionally updates the task handoff summary, task status, or stops the worker.
func (h *Hub) Inspect(ctx context.Context, in InspectInput) (InspectOutput, error) {
	out, err := h.InspectScreen(ctx, in, false)
	if err != nil {
		return InspectOutput{}, err
	}
	return out.InspectOutput, nil
}

// InspectScreen is the extended HUD inspection entrypoint supporting optional SGR ANSI capture
// and independent render_hash calculation while preserving 25-line canonical screen_hash.
func (h *Hub) InspectScreen(ctx context.Context, in InspectInput, wantANSI bool) (InspectScreenOutput, error) {
	sess, adapter, err := h.resolveSession(ctx, in.SessionID)
	if err != nil {
		return InspectScreenOutput{}, err
	}

	stopped := false
	if in.Stop {
		if err := adapter.Interrupt(ctx, toManagerSession(sess), in.ForceKill); err != nil {
			return InspectScreenOutput{}, err
		}
		stopped = true
	}

	savedTaskMeta := false
	if note := strings.TrimSpace(in.HandoffNote); note != "" && sess.TaskID != "" {
		if err := h.store.UpdateTaskHandoff(ctx, sess.TaskID, note, strings.TrimSpace(in.UserAgent)); err != nil {
			return InspectScreenOutput{}, err
		}
		payload, _ := json.Marshal(map[string]any{
			"note":       note,
			"user_agent": strings.TrimSpace(in.UserAgent),
		})
		handoffEv, _, _ := h.store.AppendEvent(ctx, store.Event{
			SessionID:   sess.ID,
			TaskID:      sess.TaskID,
			Kind:        "handoff",
			PayloadJSON: string(payload),
		})
		h.broadcast(Signal{
			Seq:       handoffEv.Seq,
			SessionID: sess.ID,
			TaskID:    sess.TaskID,
			State:     manager.State(sess.State),
			Detail:    truncateRunes(note, 120),
		})
		savedTaskMeta = true
	}
	taskStatus := strings.ToLower(strings.TrimSpace(in.TaskStatus))
	if taskStatus != "" {
		if sess.TaskID == "" {
			return InspectScreenOutput{}, errors.New("session is not bound to a task")
		}
		if err := h.SetTaskStatus(ctx, sess.TaskID, taskStatus); err != nil {
			return InspectScreenOutput{}, err
		}
		savedTaskMeta = true
	}
	if in.PlanNodes != nil {
		if sess.TaskID == "" {
			return InspectScreenOutput{}, errors.New("session is not bound to a task")
		}
		if _, err := h.UpdateTaskPlan(ctx, sess.TaskID, *in.PlanNodes); err != nil {
			return InspectScreenOutput{}, err
		}
		savedTaskMeta = true
	}

	lines := in.Lines
	if lines <= 0 {
		lines = 40
	}
	readLines := lines
	if readLines < approvalHashLines {
		readLines = approvalHashLines
	}
	timeline := h.sessionTimeline(ctx, sess.ID, 15)
	var snap manager.ScreenSnapshot
	if wantANSI {
		if ansiReader, ok := adapter.(manager.ANSIReader); ok {
			snap, err = ansiReader.ReadScreenANSI(ctx, toManagerSession(sess), readLines)
		} else {
			snap, err = adapter.ReadScreen(ctx, toManagerSession(sess), readLines)
		}
	} else {
		snap, err = adapter.ReadScreen(ctx, toManagerSession(sess), readLines)
	}
	if err != nil {
		st := manager.State(sess.State)
		if savedTaskMeta || stopped || st == manager.StateExited || st == manager.StateFailed {
			view := toSessionSummary(sess)
			view.Progress = h.getSessionProgress(sess.ID)
			alert := worker.ExtractAlert(st, "", nil, "")
			view.Alert = alert
			closedMsg := "(terminal closed; screen unavailable)"
			return InspectScreenOutput{
				InspectOutput: InspectOutput{
					Session:     view,
					Screen:      closedMsg,
					ScreenHash:  sess.ScreenHash,
					Alert:       alert,
					Timeline:    timeline,
					HandoffNote: strings.TrimSpace(in.HandoffNote),
					TaskStatus:  taskStatus,
					Stopped:     stopped,
				},
				RenderHash: computeRenderHash(false, lines, closedMsg, ""),
			}, nil
		}
		return InspectScreenOutput{}, err
	}
	hash := canonicalScreenHash(snap.Text)
	_ = h.store.UpdateSessionScreenHash(ctx, sess.ID, hash)

	displayScreen := worker.TailLines(snap.Text, lines)
	isANSI := wantANSI && snap.ANSI
	displayANSI := ""
	if isANSI {
		displayANSI = worker.SanitizeANSI(snap.ANSIText, lines)
	}
	renderHash := computeRenderHash(isANSI, lines, displayScreen, displayANSI)

	view := toSessionSummary(sess)
	view.ScreenHash = hash
	if p := worker.ExtractProgressLine(snap.Text); p != "" {
		h.setSessionProgress(sess.ID, p)
		view.Progress = p
	} else {
		view.Progress = h.getSessionProgress(sess.ID)
	}
	alert := worker.ExtractAlert(manager.State(sess.State), snap.Text, nil, "")
	if alert == nil && (manager.State(sess.State) == manager.StateIdle || manager.State(sess.State) == manager.StateWorking || manager.State(sess.State) == manager.StateStarting) {
		if detectedState, detectedAlert := worker.DetectInteractiveState(snap.Text); detectedState != "" {
			if detectedState != manager.StateNeedsApproval || !h.suppressStaleApproval(ctx, adapter, toManagerSession(sess)) {
				view.State = string(detectedState)
				alert = detectedAlert
			}
		}
	}
	view.Alert = alert

	return InspectScreenOutput{
		InspectOutput: InspectOutput{
			Session:     view,
			Screen:      displayScreen,
			ScreenHash:  hash,
			Alert:       alert,
			Timeline:    timeline,
			HandoffNote: strings.TrimSpace(in.HandoffNote),
			TaskStatus:  taskStatus,
			Stopped:     stopped,
		},
		ANSIScreen: displayANSI,
		ANSI:       isANSI,
		RenderHash: renderHash,
	}, nil
}

// InspectBatch concurrently reads up to 8 sessions (max 4 in flight, 2s per-session timeout)
// and short-circuits unchanged viewports via known_hashes when no alert is active.
func (h *Hub) InspectBatch(ctx context.Context, in InspectBatchInput) (InspectBatchOutput, error) {
	seen := make(map[string]bool, len(in.SessionIDs))
	ids := make([]string, 0, len(in.SessionIDs))
	for _, raw := range in.SessionIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return InspectBatchOutput{Items: []InspectBatchItem{}}, nil
	}
	if len(ids) > maxBatchInspectSessions {
		return InspectBatchOutput{}, fmt.Errorf("too many session_ids (%d): max %d per batch", len(ids), maxBatchInspectSessions)
	}
	lines := in.Lines
	if lines <= 0 {
		lines = 45
	}
	if lines < 10 {
		lines = 10
	}
	if lines > 120 {
		lines = 120
	}

	items := make([]InspectBatchItem, len(ids))
	sem := make(chan struct{}, maxBatchInspectWorkers)
	var wg sync.WaitGroup
	for i, id := range ids {
		wg.Add(1)
		go func(idx int, sid string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				items[idx] = InspectBatchItem{SessionID: sid, Error: ctx.Err().Error()}
				return
			}
			itemCtx, cancel := context.WithTimeout(ctx, batchInspectItemTimeout)
			defer cancel()
			out, err := h.InspectScreen(itemCtx, InspectInput{SessionID: sid, Lines: lines}, in.ANSI)
			if err != nil {
				items[idx] = InspectBatchItem{SessionID: sid, Error: err.Error()}
				return
			}
			item := InspectBatchItem{
				SessionID:  sid,
				State:      out.Session.State,
				Progress:   out.Session.Progress,
				ScreenHash: out.ScreenHash,
				RenderHash: out.RenderHash,
				ANSI:       out.ANSI,
				Alert:      out.Alert,
			}
			if prevHash := strings.TrimSpace(in.KnownHashes[sid]); prevHash != "" && prevHash == out.RenderHash && out.Alert == nil {
				item.Unchanged = true
			} else {
				item.Screen = out.Screen
				item.ANSIScreen = out.ANSIScreen
			}
			items[idx] = item
		}(i, id)
	}
	wg.Wait()
	return InspectBatchOutput{Items: items}, nil
}

// WatchInput is the parameter struct for bridge_watch.
type WatchInput struct {
	SessionID  string `json:"session_id,omitempty" jsonschema:"session ID filter"`
	TaskID     string `json:"task_id,omitempty" jsonschema:"task ID filter"`
	TimeoutSec int    `json:"timeout_sec,omitempty" jsonschema:"timeout sec (default 30, max 120)"`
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
	SessionID string   `json:"session_id,omitempty"`
	NativeID  string   `json:"native_id,omitempty"`
	Manager   string   `json:"manager,omitempty"`
	State     string   `json:"state,omitempty"`
	ToolName  string   `json:"tool_name,omitempty"`
	Files     []string `json:"files,omitempty"`
	Detail    string   `json:"detail,omitempty"`
}

// IngestHookEvent applies a structured worker hook update and wakes matching watchers.
func (h *Hub) IngestHookEvent(ctx context.Context, ev HookEvent) (string, error) {
	rawState := strings.TrimSpace(ev.State)
	toolName := strings.TrimSpace(ev.ToolName)
	st := manager.State(rawState)
	if rawState != "" && !isValidState(st) {
		return "", fmt.Errorf("invalid state %q", ev.State)
	}
	if rawState == "" && toolName == "" {
		return "", errors.New("state or tool_name is required")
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
		mgrFilter := strings.TrimSpace(ev.Manager)
		err = store.ErrNotFound
		var fallback *store.Session
		for i := range sessions {
			candidate := sessions[i]
			if candidate.NativeID != nativeID {
				continue
			}
			if mgrFilter != "" && candidate.ManagerKind != mgrFilter {
				continue
			}
			if manager.State(candidate.State) != manager.StateExited {
				sess = candidate
				err = nil
				break
			}
			if fallback == nil {
				c := candidate
				fallback = &c
			}
		}
		if err != nil && fallback != nil {
			sess = *fallback
			err = nil
		}
	} else {
		return "", errors.New("session_id or native_id is required")
	}
	if err != nil {
		return "", err
	}

	files := make([]string, 0, min(len(ev.Files), 20))
	for _, f := range ev.Files {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		files = append(files, f)
		if len(files) >= 20 {
			break
		}
	}

	if rawState != "" {
		if err := h.store.UpdateSessionState(ctx, sess.ID, string(st), ""); err != nil {
			return "", err
		}
	} else {
		// Tool-only hook: preserve current session state (never clobber needs_approval).
		st = manager.State(sess.State)
	}

	body := map[string]any{
		"source": "hook",
		"state":  st,
		"detail": strings.TrimSpace(ev.Detail),
	}
	if toolName != "" {
		body["tool_name"] = toolName
	}
	if len(files) > 0 {
		body["files"] = files
	}
	payload, _ := json.Marshal(body)
	kind := "hook_" + string(st)
	if rawState == "" && toolName != "" {
		kind = "hook_tool"
	}
	hookEv, _, _ := h.store.AppendEvent(ctx, store.Event{
		SessionID:   sess.ID,
		TaskID:      sess.TaskID,
		Kind:        kind,
		PayloadJSON: string(payload),
	})
	progressLine := strings.TrimSpace(ev.Detail)
	if progressLine == "" && toolName != "" {
		progressLine = toolName
		if len(files) > 0 {
			progressLine += " " + files[0]
		}
	}
	if progressLine != "" {
		h.setSessionProgress(sess.ID, progressLine)
	}
	h.broadcast(Signal{
		Seq:       hookEv.Seq,
		SessionID: sess.ID,
		TaskID:    sess.TaskID,
		State:     st,
		Detail:    strings.TrimSpace(ev.Detail),
		Progress:  h.getSessionProgress(sess.ID),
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
		out.Alert = worker.ExtractAlert(sig.State, "", sig.ExitCode, sig.Detail)
		return out
	}
	out.AttachCmd = sess.AttachCmd
	if snap, err := adapter.ReadScreen(ctx, toManagerSession(sess), approvalHashLines); err == nil {
		hash := canonicalScreenHash(snap.Text)
		out.ScreenHash = hash
		_ = h.store.UpdateSessionState(ctx, sess.ID, string(sig.State), hash)
		out.Alert = worker.ExtractAlert(sig.State, snap.Text, sig.ExitCode, sig.Detail)
	} else {
		out.Alert = worker.ExtractAlert(sig.State, "", sig.ExitCode, sig.Detail)
	}
	return out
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
