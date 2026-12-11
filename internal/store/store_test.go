package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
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

func TestReconcileMissingSessionsAndRecycledNativeID(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if _, err := st.CreateTask(ctx, Task{ID: "task-old", Title: "Old", Goal: "Old", WorkspaceDir: "/repo"}); err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	if _, err := st.UpsertSession(ctx, Session{
		ID:              "sess-old",
		TaskID:          "task-old",
		ManagerKind:     "herdr",
		ManagerEndpoint: "/tmp/herdr.sock",
		NativeID:        "w1:p1",
		WorkerKind:      "codex",
		State:           "working",
	}); err != nil {
		t.Fatalf("UpsertSession: %v", err)
	}

	// Reconciling with empty live set marks the vanished session as exited.
	if err := st.MarkMissingSessionsExited(ctx, "herdr", "/tmp/herdr.sock", map[string]bool{}, time.Now().UTC().Add(time.Second)); err != nil {
		t.Fatalf("MarkMissingSessionsExited: %v", err)
	}
	exited, err := st.GetSession(ctx, "sess-old")
	if err != nil || exited.State != "exited" {
		t.Fatalf("after reconcile: %+v, err=%v; want exited", exited, err)
	}

	// After manager restart, a new unrelated terminal reuses native_id w1:p1 with no task_id.
	// It must NOT hijack task-old!
	reused, err := st.UpsertSession(ctx, Session{
		ID:              "sess-new",
		ManagerKind:     "herdr",
		ManagerEndpoint: "/tmp/herdr.sock",
		NativeID:        "w1:p1",
		WorkerKind:      "generic",
		State:           "working",
	})
	if err != nil {
		t.Fatalf("UpsertSession(reused): %v", err)
	}
	if reused.TaskID != "" {
		t.Fatalf("recycled native_id hijacked old task_id %q; want empty", reused.TaskID)
	}

	// Recovering a live session from OSC error ('failed') back to 'working' MUST preserve task_id & worker_kind.
	if _, err := st.UpsertSession(ctx, Session{
		ID:              "sess-live-err",
		TaskID:          "task-old",
		ManagerKind:     "herdr-core",
		ManagerEndpoint: "/tmp/hc.sock",
		NativeID:        "t9",
		WorkerKind:      "codex",
		State:           "failed",
	}); err != nil {
		t.Fatalf("UpsertSession(failed): %v", err)
	}
	recovered, err := st.UpsertSession(ctx, Session{
		ID:              "sess-ignored",
		ManagerKind:     "herdr-core",
		ManagerEndpoint: "/tmp/hc.sock",
		NativeID:        "t9",
		State:           "working",
	})
	if err != nil || recovered.TaskID != "task-old" || recovered.WorkerKind != "codex" {
		t.Fatalf("recovering from failed lost task/worker binding: %+v, err=%v", recovered, err)
	}
}

func TestLegacySchemaMigrationToUserVersion1(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.sqlite")

	// Create a pre-v1 database without tasks.plan_json (user_version = 0) and seed an existing row.
	rawDB, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	legacySQL := `
CREATE TABLE tasks (
  id              TEXT PRIMARY KEY,
  title           TEXT NOT NULL,
  goal            TEXT NOT NULL,
  workspace_dir   TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'active',
  handoff_summary TEXT NOT NULL DEFAULT '',
  last_user_agent TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);
INSERT INTO tasks (id, title, goal, workspace_dir, status, created_at, updated_at)
VALUES ('t-legacy', 'Legacy', 'Keep working', '/repo', 'active', 1000, 1000);
`
	if _, err := rawDB.ExecContext(ctx, legacySQL); err != nil {
		t.Fatalf("seed legacy db: %v", err)
	}
	_ = rawDB.Close()

	// Opening with Store must seamlessly migrate to user_version = 1 and preserve existing tasks.
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open(legacy): %v", err)
	}
	defer func() { _ = st.Close() }()

	var ver int
	if err := st.db.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&ver); err != nil || ver != 1 {
		t.Fatalf("user_version = %d, err=%v; want 1", ver, err)
	}
	got, err := st.GetTask(ctx, "t-legacy")
	if err != nil || got.Title != "Legacy" || got.PlanJSON != "" {
		t.Fatalf("migrated task = %+v, err=%v", got, err)
	}
	if err := st.UpdateTaskPlan(ctx, "t-legacy", `[{"id":"n1","label":"Step 1","status":"pending"}]`); err != nil {
		t.Fatalf("UpdateTaskPlan: %v", err)
	}
	got2, err := st.GetTask(ctx, "t-legacy")
	if err != nil || got2.PlanJSON == "" {
		t.Fatalf("reloaded migrated task = %+v, err=%v", got2, err)
	}
}

func TestSpaceEventsSessionEventsAndPruning(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)

	if maxSeq, err := st.MaxEventSeq(ctx); err != nil || maxSeq != 0 {
		t.Fatalf("MaxEventSeq(empty) = %d, %v; want 0", maxSeq, err)
	}
	// Empty session/task filters must short-circuit cleanly without SQL syntax error.
	if evs, err := st.ListSpaceEvents(ctx, nil, nil, 0, 10); err != nil || len(evs) != 0 {
		t.Fatalf("ListSpaceEvents(empty) = %v, %v; want nil, nil", evs, err)
	}

	if _, err := st.CreateTask(ctx, Task{ID: "t-sp", Title: "Space", Goal: "G", WorkspaceDir: "/repo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.UpsertSession(ctx, Session{
		ID: "s-sp", TaskID: "t-sp", ManagerKind: "herdr", ManagerEndpoint: "/tmp/h.sock",
		NativeID: "w1:p1", WorkerKind: "codex", Cwd: "/repo", State: "working",
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateSessionScreenHash(ctx, "s-sp", "hash1234"); err != nil {
		t.Fatalf("UpdateSessionScreenHash: %v", err)
	}

	oldTime := time.Now().UTC().Add(-10 * 24 * time.Hour)
	for i := 0; i < 4; i++ {
		ts := time.Now().UTC()
		if i == 0 {
			ts = oldTime
		}
		if _, _, err := st.AppendEvent(ctx, Event{
			SessionID:   "s-sp",
			TaskID:      "t-sp",
			Kind:        "user_sent",
			PayloadJSON: `{"text":"msg"}`,
			CreatedAt:   ts,
		}); err != nil {
			t.Fatal(err)
		}
	}

	// Initial load (afterSeq=0, limit=2) returns the LATEST 2 events in ascending seq order.
	latest, err := st.ListSpaceEvents(ctx, []string{"s-sp", "s-sp"}, []string{"t-sp"}, 0, 2)
	if err != nil || len(latest) != 2 || latest[0].Seq != 3 || latest[1].Seq != 4 {
		t.Fatalf("ListSpaceEvents(latest 2) = %+v, err=%v; want seqs 3,4", latest, err)
	}
	// Incremental load (afterSeq=2) returns seqs 3,4.
	inc, err := st.ListSpaceEvents(ctx, nil, []string{"t-sp"}, 2, 10)
	if err != nil || len(inc) != 2 || inc[0].Seq != 3 || inc[1].Seq != 4 {
		t.Fatalf("ListSpaceEvents(afterSeq=2) = %+v, err=%v; want seqs 3,4", inc, err)
	}
	// ListSessionEvents returns chronological tail.
	sessEvs, err := st.ListSessionEvents(ctx, "s-sp", 2)
	if err != nil || len(sessEvs) != 2 || sessEvs[0].Seq != 3 || sessEvs[1].Seq != 4 {
		t.Fatalf("ListSessionEvents = %+v, err=%v", sessEvs, err)
	}
	if maxSeq, err := st.MaxEventSeq(ctx); err != nil || maxSeq != 4 {
		t.Fatalf("MaxEventSeq = %d, %v; want 4", maxSeq, err)
	}

	// PruneOldRecords deletes events older than cutoff and keeps newer ones.
	if err := st.PruneOldRecords(ctx, time.Now().UTC().Add(-24*time.Hour)); err != nil {
		t.Fatalf("PruneOldRecords: %v", err)
	}
	afterPrune, err := st.ListEventsSince(ctx, 0, 10)
	if err != nil || len(afterPrune) != 3 {
		t.Fatalf("ListEventsSince after prune = %d items, err=%v; want 3", len(afterPrune), err)
	}

	// DeleteEvent & DeleteTask & ErrNotFound branches.
	if err := st.DeleteEvent(ctx, afterPrune[0].Seq); err != nil {
		t.Fatalf("DeleteEvent: %v", err)
	}
	if _, err := st.CreateTask(ctx, Task{ID: "t-del", Title: "Del", Goal: "G", WorkspaceDir: "/repo"}); err != nil {
		t.Fatal(err)
	}
	if err := st.DeleteTask(ctx, "t-del"); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	if err := st.UpdateTaskHandoff(ctx, "missing", "note", "dsh"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateTaskHandoff(missing) = %v; want ErrNotFound", err)
	}
	if err := st.UpdateTaskPlan(ctx, "missing", "[]"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateTaskPlan(missing) = %v; want ErrNotFound", err)
	}
}
