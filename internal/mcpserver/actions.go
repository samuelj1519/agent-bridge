package mcpserver

import (
	"context"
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
