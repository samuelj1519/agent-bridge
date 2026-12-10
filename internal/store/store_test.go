package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "bridge.sqlite")
	st, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("Close(): %v", err)
		}
	})
	return st
}

func TestTasksCRUD(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	created, err := st.CreateTask(ctx, Task{
		ID:           "task-1",
		Title:        "Refactor auth",
		Goal:         "Migrate session middleware",
		WorkspaceDir: "/tmp/repo",
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if created.Status != "active" {
		t.Fatalf("Status = %q; want active", created.Status)
	}

	if err := st.UpdateTaskHandoff(ctx, "task-1", "Waiting for unit tests", "codex"); err != nil {
		t.Fatalf("UpdateTaskHandoff: %v", err)
	}
	got, err := st.GetTask(ctx, "task-1")
	if err != nil {
		t.Fatalf("GetTask: %v", err)
	}
	if got.HandoffSummary != "Waiting for unit tests" || got.LastUserAgent != "codex" {
		t.Fatalf("got handoff=%q agent=%q", got.HandoffSummary, got.LastUserAgent)
	}

	if err := st.UpdateTaskStatus(ctx, "task-1", "done"); err != nil {
		t.Fatalf("UpdateTaskStatus: %v", err)
	}
	active, err := st.ListTasks(ctx, false)
	if err != nil || len(active) != 0 {
		t.Fatalf("ListTasks(includeDone=false) = %v, %v; want empty", active, err)
	}
	all, err := st.ListTasks(ctx, true)
	if err != nil || len(all) != 1 {
		t.Fatalf("ListTasks(includeDone=true) = %v, %v; want 1", all, err)
	}
}

func TestSessionUpsertAndEventIdempotency(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.CreateTask(ctx, Task{ID: "t1", Title: "T1", Goal: "G1", WorkspaceDir: "/repo"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}

	s1, err := st.UpsertSession(ctx, Session{
		ID:              "sess-1",
		TaskID:          "t1",
		ManagerKind:     "herdr-core",
		ManagerEndpoint: "/tmp/hc.sock",
		NativeID:        "t7",
		WorkerKind:      "codex",
		Title:           "Codex worker",
		Cwd:             "/repo",
		State:           "working",
		AttachCmd:       "hc attach t7",
	})
	if err != nil {
		t.Fatalf("UpsertSession(1): %v", err)
	}

	// Re-upserting from manager discovery without task_id or worker_kind preserves existing binding.
	s2, err := st.UpsertSession(ctx, Session{
		ID:              "sess-ignored",
		ManagerKind:     "herdr-core",
		ManagerEndpoint: "/tmp/hc.sock",
		NativeID:        "t7",
		State:           "needs_approval",
		ScreenHash:      "abcdef0123456789",
	})
	if err != nil {
		t.Fatalf("UpsertSession(2): %v", err)
	}
	if s2.ID != s1.ID || s2.TaskID != "t1" || s2.WorkerKind != "codex" || s2.State != "needs_approval" {
		t.Fatalf("UpsertSession(2) unexpected state: %+v", s2)
	}

	ev1, dup, err := st.AppendEvent(ctx, Event{
		SessionID:      s1.ID,
		TaskID:         "t1",
		Kind:           "user_sent",
		PayloadJSON:    `{"text":"run tests"}`,
		IdempotencyKey: "send-123",
	})
	if err != nil || dup || ev1.Seq <= 0 {
		t.Fatalf("AppendEvent(1) = %+v, dup=%v, err=%v", ev1, dup, err)
	}

	ev2, dup, err := st.AppendEvent(ctx, Event{
		SessionID:      s1.ID,
		TaskID:         "t1",
		Kind:           "user_sent",
		PayloadJSON:    `{"text":"run tests"}`,
		IdempotencyKey: "send-123",
	})
	if err != nil || !dup || ev2.Seq != ev1.Seq {
		t.Fatalf("AppendEvent(dup) = %+v, dup=%v, err=%v; want seq=%d dup=true", ev2, dup, err, ev1.Seq)
	}

	since, err := st.ListEventsSince(ctx, 0, 10)
	if err != nil || len(since) != 1 {
		t.Fatalf("ListEventsSince = %v, %v; want 1", since, err)
	}

	if _, err := st.GetSession(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSession(missing) err = %v; want ErrNotFound", err)
	}
}
