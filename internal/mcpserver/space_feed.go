package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"

	"github.com/samuelj1519/agent-bridge/internal/store"
)

// SpaceFeedInput filters the unified single-space activity timeline.
type SpaceFeedInput struct {
	Cwd        string
	Since      int64
	Limit      int
	TaskIDs    []string
	SessionIDs []string
}

// SpaceFeedItem is one chronological entry in a space's group-chat timeline.
type SpaceFeedItem struct {
	Seq       int64    `json:"seq"`
	Kind      string   `json:"kind"`
	SessionID string   `json:"session_id,omitempty"`
	TaskID    string   `json:"task_id,omitempty"`
	Worker    string   `json:"worker,omitempty"`
	Manager   string   `json:"manager,omitempty"`
	Title     string   `json:"title,omitempty"`
	State     string   `json:"state,omitempty"`
	Summary   string   `json:"summary"`
	ToolName  string   `json:"tool_name,omitempty"`
	Files     []string `json:"files,omitempty"`
	Detail    string   `json:"detail,omitempty"`
	CreatedAt int64    `json:"created_at"`
}

// SpaceFeedOutput is returned by GET /api/space/feed.
type SpaceFeedOutput struct {
	Items  []SpaceFeedItem `json:"items"`
	MaxSeq int64           `json:"max_seq"`
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func canonicalWorkspacePath(p string) string {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	return clean
}

// MatchesWorkspacePath reports whether sessionPath belongs to workspaceDir
// (exact match, nested subdirectory, or `<workspace>.worktrees/*`), normalizing macOS symlinks.
func MatchesWorkspacePath(sessionPath, workspaceDir string) bool {
	ws := canonicalWorkspacePath(workspaceDir)
	sc := canonicalWorkspacePath(sessionPath)
	if ws == "" || sc == "" {
		return false
	}
	if sc == ws {
		return true
	}
	if strings.HasPrefix(sc, ws+string(filepath.Separator)) {
		return true
	}
	if strings.HasPrefix(sc, ws+".worktrees"+string(filepath.Separator)) {
		return true
	}
	return false
}

// SpaceFeed aggregates persisted events across all sessions and tasks belonging to one workspace.
func (h *Hub) SpaceFeed(ctx context.Context, in SpaceFeedInput) (SpaceFeedOutput, error) {
	cwd := strings.TrimSpace(in.Cwd)
	if cwd == "" || !filepath.IsAbs(cwd) {
		return SpaceFeedOutput{}, errors.New("cwd must be an absolute path")
	}

	limit := in.Limit
	if limit <= 0 {
		limit = 80
	}
	if limit > 200 {
		limit = 200
	}

	allSessions, err := h.store.ListSessions(ctx, "")
	if err != nil {
		return SpaceFeedOutput{}, err
	}
	allTasks, err := h.store.ListTasks(ctx, true)
	if err != nil {
		return SpaceFeedOutput{}, err
	}

	sessByID := make(map[string]store.Session, len(allSessions))
	sessionIDs := make([]string, 0, len(in.SessionIDs)+len(allSessions))
	sessionIDs = append(sessionIDs, in.SessionIDs...)
	for _, s := range allSessions {
		sessByID[s.ID] = s
		if MatchesWorkspacePath(s.Cwd, cwd) {
			sessionIDs = append(sessionIDs, s.ID)
		}
	}

	taskIDs := make([]string, 0, len(in.TaskIDs)+len(allTasks))
	taskIDs = append(taskIDs, in.TaskIDs...)
	for _, t := range allTasks {
		if MatchesWorkspacePath(t.WorkspaceDir, cwd) {
			taskIDs = append(taskIDs, t.ID)
		}
	}

	events, err := h.store.ListSpaceEvents(ctx, sessionIDs, taskIDs, in.Since, limit)
	if err != nil {
		return SpaceFeedOutput{}, err
	}

	items := make([]SpaceFeedItem, 0, len(events))
	for _, ev := range events {
		item, ok := mapSpaceFeedEvent(ev, sessByID[ev.SessionID])
		if !ok {
			continue
		}
		items = append(items, item)
	}

	maxSeq := in.Since
	if len(events) > 0 {
		maxSeq = events[len(events)-1].Seq
	} else if maxSeq <= 0 {
		if dbMax, err := h.store.MaxEventSeq(ctx); err == nil {
			maxSeq = dbMax
		}
	}

	return SpaceFeedOutput{Items: items, MaxSeq: maxSeq}, nil
}

func mapSpaceFeedEvent(ev store.Event, sess store.Session) (SpaceFeedItem, bool) {
	var body struct {
		Text      string   `json:"text"`
		Prompt    string   `json:"prompt"`
		State     string   `json:"state"`
		Detail    string   `json:"detail"`
		Decision  string   `json:"decision"`
		Note      string   `json:"note"`
		UserAgent string   `json:"user_agent"`
		Worker    string   `json:"worker"`
		Manager   string   `json:"manager"`
		ToolName  string   `json:"tool_name"`
		Files     []string `json:"files"`
	}
	_ = json.Unmarshal([]byte(ev.PayloadJSON), &body)

	workerName := sess.WorkerKind
	if workerName == "" {
		workerName = body.Worker
	}
	managerName := sess.ManagerKind
	if managerName == "" {
		managerName = body.Manager
	}

	item := SpaceFeedItem{
		Seq:       ev.Seq,
		SessionID: ev.SessionID,
		TaskID:    ev.TaskID,
		Worker:    workerName,
		Manager:   managerName,
		Title:     sess.Title,
		State:     strings.TrimSpace(body.State),
		ToolName:  strings.TrimSpace(body.ToolName),
		Files:     body.Files,
		Detail:    truncateRunes(strings.TrimSpace(body.Detail), 500),
		CreatedAt: ev.CreatedAt.UnixMilli(),
	}

	switch {
	case ev.Kind == "user_sent":
		item.Kind = "user_prompt"
		item.Summary = truncateRunes(strings.TrimSpace(body.Text), 500)
		if item.Summary == "" {
			return SpaceFeedItem{}, false
		}
	case ev.Kind == "session_started":
		item.Kind = "session_started"
		item.State = "starting"
		p := truncateRunes(strings.TrimSpace(body.Prompt), 240)
		if p != "" {
			item.Summary = p
		} else {
			item.Summary = "started " + workerName
		}
	case ev.Kind == "approval_resolved":
		item.Kind = "approval_resolved"
		item.State = "working"
		item.Summary = "approval: " + strings.TrimSpace(body.Decision)
	case ev.Kind == "handoff":
		item.Kind = "handoff"
		item.Summary = truncateRunes(strings.TrimSpace(body.Note), 500)
		if body.UserAgent != "" {
			item.Detail = body.UserAgent
		}
	case ev.Kind == "hook_tool" || (strings.HasPrefix(ev.Kind, "hook_") && item.ToolName != ""):
		item.Kind = "hook_tool"
		if item.Detail != "" {
			item.Summary = item.Detail
		} else if item.ToolName != "" {
			item.Summary = item.ToolName
			if len(item.Files) > 0 {
				item.Summary += " " + item.Files[0]
			}
		} else {
			item.Summary = "tool step"
		}
	case strings.HasPrefix(ev.Kind, "hook_"):
		item.Kind = "hook_state"
		if item.Detail != "" {
			item.Summary = item.Detail
		} else {
			item.Summary = strings.TrimPrefix(ev.Kind, "hook_")
		}
	case ev.Kind == "state_changed" || ev.Kind == "session_exited":
		item.Kind = "state_changed"
		if item.State == "" && ev.Kind == "session_exited" {
			item.State = "exited"
		}
		if item.Detail != "" {
			item.Summary = item.Detail
		} else {
			item.Summary = item.State
		}
	default:
		return SpaceFeedItem{}, false
	}

	return item, true
}
