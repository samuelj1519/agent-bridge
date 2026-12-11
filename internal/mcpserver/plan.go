package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/samuelj1519/agent-bridge/internal/manager"
)

const (
	maxPlanNodes      = 24
	maxPlanLabelRunes = 64
)

var planNodeIDPattern = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,32}$`)

// PlanNode describes one optional dependency node in a task's emergent execution DAG.
type PlanNode struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Status    string   `json:"status,omitempty"`
	SessionID string   `json:"session_id,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
}

func (h *Hub) taskLock(taskID string) *sync.Mutex {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.taskLocks == nil {
		h.taskLocks = make(map[string]*sync.Mutex)
	}
	if l, ok := h.taskLocks[taskID]; ok {
		return l
	}
	l := &sync.Mutex{}
	h.taskLocks[taskID] = l
	return l
}

func normalizePlanStatus(raw string) (string, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return "pending", nil
	}
	switch s {
	case "pending", "running", "done", "failed", "skipped":
		return s, nil
	default:
		return "", fmt.Errorf("invalid plan node status %q (must be pending, running, done, failed, or skipped)", raw)
	}
}

// ValidatePlanNodes normalizes and validates a task DAG using Kahn topological cycle detection.
func ValidatePlanNodes(nodes []PlanNode) ([]PlanNode, error) {
	if len(nodes) == 0 {
		return nil, nil
	}
	if len(nodes) > maxPlanNodes {
		return nil, fmt.Errorf("too many plan_nodes (%d): max %d", len(nodes), maxPlanNodes)
	}

	out := make([]PlanNode, len(nodes))
	idxByID := make(map[string]int, len(nodes))
	for i, n := range nodes {
		id := strings.TrimSpace(n.ID)
		if !planNodeIDPattern.MatchString(id) {
			return nil, fmt.Errorf("invalid plan node id %q (must match [a-zA-Z0-9_-]{1,32})", n.ID)
		}
		if _, dup := idxByID[id]; dup {
			return nil, fmt.Errorf("duplicate plan node id %q", id)
		}
		label := strings.TrimSpace(n.Label)
		if label == "" {
			return nil, fmt.Errorf("plan node %q label is required", id)
		}
		if utf8.RuneCountInString(label) > maxPlanLabelRunes {
			label = string([]rune(label)[:maxPlanLabelRunes])
		}
		status, err := normalizePlanStatus(n.Status)
		if err != nil {
			return nil, err
		}
		idxByID[id] = i
		out[i] = PlanNode{
			ID:        id,
			Label:     label,
			Status:    status,
			SessionID: strings.TrimSpace(n.SessionID),
		}
	}

	// Validate depends_on references and run Kahn topological sort for cycle detection.
	indegree := make([]int, len(out))
	dependents := make([][]int, len(out))
	for i, n := range nodes {
		seenDep := make(map[string]bool, len(n.DependsOn))
		deps := make([]string, 0, len(n.DependsOn))
		for _, rawDep := range n.DependsOn {
			dep := strings.TrimSpace(rawDep)
			if dep == "" || seenDep[dep] {
				continue
			}
			if dep == out[i].ID {
				return nil, fmt.Errorf("plan node %q cannot depend on itself", out[i].ID)
			}
			depIdx, ok := idxByID[dep]
			if !ok {
				return nil, fmt.Errorf("plan node %q depends on unknown id %q", out[i].ID, dep)
			}
			seenDep[dep] = true
			deps = append(deps, dep)
			dependents[depIdx] = append(dependents[depIdx], i)
			indegree[i]++
		}
		out[i].DependsOn = deps
	}

	queue := make([]int, 0, len(out))
	for i, d := range indegree {
		if d == 0 {
			queue = append(queue, i)
		}
	}
	visited := 0
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		visited++
		for _, nxt := range dependents[cur] {
			indegree[nxt]--
			if indegree[nxt] == 0 {
				queue = append(queue, nxt)
			}
		}
	}
	if visited != len(out) {
		return nil, errors.New("plan_nodes contains a dependency cycle")
	}
	return out, nil
}

func decodePlanJSON(raw string) []PlanNode {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var nodes []PlanNode
	if err := json.Unmarshal([]byte(raw), &nodes); err != nil || len(nodes) == 0 {
		return nil
	}
	return nodes
}

// UpdateTaskPlan validates and replaces (or clears when empty) a task's emergent DAG plan.
func (h *Hub) UpdateTaskPlan(ctx context.Context, taskID string, nodes []PlanNode) ([]PlanNode, error) {
	tid := strings.TrimSpace(taskID)
	if tid == "" {
		return nil, errors.New("task_id is required")
	}
	validated, err := ValidatePlanNodes(nodes)
	if err != nil {
		return nil, err
	}

	lock := h.taskLock(tid)
	lock.Lock()
	defer lock.Unlock()

	serialized := ""
	if len(validated) > 0 {
		b, err := json.Marshal(validated)
		if err != nil {
			return nil, err
		}
		serialized = string(b)
	}
	if err := h.store.UpdateTaskPlan(ctx, tid, serialized); err != nil {
		return nil, err
	}
	// Task-level SSE signal with empty SessionID so WatchCoordinator ignores it while
	// DSH Client UI refreshes Mini-DAG live across windows.
	h.broadcast(Signal{
		TaskID: tid,
		State:  manager.StateWorking,
		Detail: "plan_updated",
	})
	return validated, nil
}

// PatchTaskPlanNode atomically updates one node's status inside a task's DAG under taskLock
// so human manual overrides (done/skipped/pending) never clobber concurrent AI plan updates.
func (h *Hub) PatchTaskPlanNode(ctx context.Context, taskID, nodeID, status string) ([]PlanNode, error) {
	tid := strings.TrimSpace(taskID)
	nid := strings.TrimSpace(nodeID)
	if tid == "" || nid == "" {
		return nil, errors.New("task_id and node_id are required")
	}
	normStatus, err := normalizePlanStatus(status)
	if err != nil {
		return nil, err
	}

	lock := h.taskLock(tid)
	lock.Lock()
	defer lock.Unlock()

	task, err := h.store.GetTask(ctx, tid)
	if err != nil {
		return nil, err
	}
	nodes := decodePlanJSON(task.PlanJSON)
	found := false
	for i := range nodes {
		if nodes[i].ID == nid {
			nodes[i].Status = normStatus
			found = true
			break
		}
	}
	if !found {
		return nil, fmt.Errorf("plan node %q not found in task %q", nid, tid)
	}
	b, err := json.Marshal(nodes)
	if err != nil {
		return nil, err
	}
	if err := h.store.UpdateTaskPlan(ctx, tid, string(b)); err != nil {
		return nil, err
	}
	h.broadcast(Signal{
		TaskID: tid,
		State:  manager.StateWorking,
		Detail: "plan_updated",
	})
	return nodes, nil
}
