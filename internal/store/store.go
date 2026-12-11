// Package store persists tasks, sessions, and events in a single SQLite (WAL) database.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // Register pure-Go SQLite driver.
)

// ErrNotFound indicates a requested task, session, or event does not exist.
var ErrNotFound = errors.New("not found")

const schemaSQL = `
CREATE TABLE IF NOT EXISTS tasks (
  id              TEXT PRIMARY KEY,
  title           TEXT NOT NULL,
  goal            TEXT NOT NULL,
  workspace_dir   TEXT NOT NULL,
  status          TEXT NOT NULL DEFAULT 'active',
  handoff_summary TEXT NOT NULL DEFAULT '',
  last_user_agent TEXT NOT NULL DEFAULT '',
  plan_json       TEXT NOT NULL DEFAULT '',
  created_at      INTEGER NOT NULL,
  updated_at      INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS sessions (
  id               TEXT PRIMARY KEY,
  task_id          TEXT REFERENCES tasks(id),
  manager_kind     TEXT NOT NULL,
  manager_endpoint TEXT NOT NULL,
  native_id        TEXT NOT NULL,
  worker_kind      TEXT NOT NULL,
  title            TEXT NOT NULL DEFAULT '',
  cwd              TEXT NOT NULL DEFAULT '',
  state            TEXT NOT NULL DEFAULT 'starting',
  screen_hash      TEXT NOT NULL DEFAULT '',
  attach_cmd       TEXT NOT NULL DEFAULT '',
  updated_at       INTEGER NOT NULL,
  UNIQUE(manager_kind, manager_endpoint, native_id)
);

CREATE TABLE IF NOT EXISTS events (
  seq             INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id      TEXT REFERENCES sessions(id),
  task_id         TEXT REFERENCES tasks(id),
  kind            TEXT NOT NULL,
  payload_json    TEXT NOT NULL,
  idempotency_key TEXT UNIQUE,
  created_at      INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_events_session_seq ON events(session_id, seq);
CREATE INDEX IF NOT EXISTS idx_events_task_seq ON events(task_id, seq);
`

// Task represents a user-level work unit shared across User Agents.
type Task struct {
	ID             string
	Title          string
	Goal           string
	WorkspaceDir   string
	Status         string
	HandoffSummary string
	LastUserAgent  string
	PlanJSON       string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// Session represents one backend-managed worker agent session.
type Session struct {
	ID              string
	TaskID          string
	ManagerKind     string
	ManagerEndpoint string
	NativeID        string
	WorkerKind      string
	Title           string
	Cwd             string
	State           string
	ScreenHash      string
	AttachCmd       string
	UpdatedAt       time.Time
}

// Event represents one normalized timeline entry or deduplicated user action.
type Event struct {
	Seq            int64
	SessionID      string
	TaskID         string
	Kind           string
	PayloadJSON    string
	IdempotencyKey string
	CreatedAt      time.Time
}

// Store wraps a single-writer SQLite WAL database.
type Store struct {
	db *sql.DB
}

// Open opens or creates the SQLite WAL database at path and applies the schema.
func Open(ctx context.Context, path string) (*Store, error) {
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create store directory: %w", err)
		}
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)

	for _, pragma := range []string{
		"PRAGMA journal_mode=WAL;",
		"PRAGMA busy_timeout=5000;",
		"PRAGMA foreign_keys=ON;",
	} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("configure sqlite (%s): %w", pragma, err)
		}
	}
	if _, err := db.ExecContext(ctx, schemaSQL); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	if path != ":memory:" && !strings.HasPrefix(path, "file:") {
		_ = os.Chmod(path, 0o600)
	}
	return &Store{db: db}, nil
}

func migrate(ctx context.Context, db *sql.DB) error {
	var version int
	if err := db.QueryRowContext(ctx, "PRAGMA user_version;").Scan(&version); err != nil {
		return fmt.Errorf("read user_version: %w", err)
	}
	if version >= 1 {
		return nil
	}

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	hasPlanJSON, err := tableHasColumn(ctx, tx, "tasks", "plan_json")
	if err != nil {
		return err
	}
	if !hasPlanJSON {
		if _, err := tx.ExecContext(ctx, `ALTER TABLE tasks ADD COLUMN plan_json TEXT NOT NULL DEFAULT '';`); err != nil {
			return fmt.Errorf("add tasks.plan_json: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, `PRAGMA user_version = 1;`); err != nil {
		return fmt.Errorf("set user_version=1: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration tx: %w", err)
	}
	return nil
}

func tableHasColumn(ctx context.Context, tx *sql.Tx, table, column string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `PRAGMA table_info(`+table+`);`)
	if err != nil {
		return false, fmt.Errorf("pragma table_info(%s): %w", table, err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var (
			cid        int
			name, ctyp string
			notNull    int
			dflt       sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &ctyp, &notNull, &dflt, &pk); err != nil {
			return false, fmt.Errorf("scan table_info(%s): %w", table, err)
		}
		if name == column {
			return true, nil
		}
	}
	if err := rows.Err(); err != nil {
		return false, fmt.Errorf("iterate table_info(%s): %w", table, err)
	}
	return false, nil
}

// Close closes the underlying SQLite connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// CreateTask inserts a new task record.
func (s *Store) CreateTask(ctx context.Context, t Task) (Task, error) {
	now := time.Now().UTC()
	if t.CreatedAt.IsZero() {
		t.CreatedAt = now
	}
	if t.UpdatedAt.IsZero() {
		t.UpdatedAt = t.CreatedAt
	}
	if t.Status == "" {
		t.Status = "active"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO tasks (id, title, goal, workspace_dir, status, handoff_summary, last_user_agent, plan_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, t.Goal, t.WorkspaceDir, t.Status, t.HandoffSummary, t.LastUserAgent, t.PlanJSON,
		t.CreatedAt.UnixMilli(), t.UpdatedAt.UnixMilli(),
	)
	if err != nil {
		return Task{}, fmt.Errorf("insert task: %w", err)
	}
	return t, nil
}

// GetTask fetches one task by ID.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, title, goal, workspace_dir, status, handoff_summary, last_user_agent, plan_json, created_at, updated_at
		FROM tasks WHERE id = ?`, id)
	return scanTask(row)
}

// ListTasks returns tasks ordered by most recently updated first.
func (s *Store) ListTasks(ctx context.Context, includeDone bool) ([]Task, error) {
	query := `
		SELECT id, title, goal, workspace_dir, status, handoff_summary, last_user_agent, plan_json, created_at, updated_at
		FROM tasks`
	if !includeDone {
		query += ` WHERE status != 'done'`
	}
	query += ` ORDER BY updated_at DESC`

	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("list tasks: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate tasks: %w", err)
	}
	return out, nil
}

// UpdateTaskHandoff updates a task's handoff summary and optional last User Agent label.
func (s *Store) UpdateTaskHandoff(ctx context.Context, id, summary, userAgent string) error {
	now := time.Now().UTC().UnixMilli()
	res, err := s.db.ExecContext(ctx, `
		UPDATE tasks
		SET handoff_summary = ?,
		    last_user_agent = CASE WHEN ? != '' THEN ? ELSE last_user_agent END,
		    updated_at = ?
		WHERE id = ?`, summary, userAgent, userAgent, now, id)
	if err != nil {
		return fmt.Errorf("update task handoff: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("task handoff rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateTaskStatus updates a task's status (active, paused, done).
func (s *Store) UpdateTaskStatus(ctx context.Context, id, status string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`,
		status, time.Now().UTC().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("update task status: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("task status rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateTaskPlan updates a task's serialized emergent DAG plan_json.
func (s *Store) UpdateTaskPlan(ctx context.Context, id, planJSON string) error {
	res, err := s.db.ExecContext(ctx, `UPDATE tasks SET plan_json = ?, updated_at = ? WHERE id = ?`,
		planJSON, time.Now().UTC().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("update task plan: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("task plan rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertSession inserts or updates a session keyed by (manager_kind, manager_endpoint, native_id).
// Existing non-empty task_id and worker_kind are preserved when the incoming update omits them.
func (s *Store) UpsertSession(ctx context.Context, sess Session) (Session, error) {
	if sess.UpdatedAt.IsZero() {
		sess.UpdatedAt = time.Now().UTC()
	}
	if sess.State == "" {
		sess.State = "starting"
	}
	if sess.WorkerKind == "" {
		sess.WorkerKind = "generic"
	}
	taskID := nullString(sess.TaskID)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions (
			id, task_id, manager_kind, manager_endpoint, native_id,
			worker_kind, title, cwd, state, screen_hash, attach_cmd, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(manager_kind, manager_endpoint, native_id) DO UPDATE SET
			task_id     = CASE
				WHEN excluded.task_id IS NOT NULL THEN excluded.task_id
				WHEN sessions.state = 'exited' AND excluded.state NOT IN ('exited', 'failed') THEN NULL
				ELSE sessions.task_id
			END,
			worker_kind = CASE
				WHEN excluded.worker_kind != 'generic' THEN excluded.worker_kind
				WHEN sessions.state = 'exited' AND excluded.state NOT IN ('exited', 'failed') THEN excluded.worker_kind
				ELSE sessions.worker_kind
			END,
			title       = CASE WHEN excluded.title != '' THEN excluded.title ELSE sessions.title END,
			cwd         = CASE WHEN excluded.cwd != '' THEN excluded.cwd ELSE sessions.cwd END,
			state       = excluded.state,
			screen_hash = CASE WHEN excluded.screen_hash != '' THEN excluded.screen_hash ELSE sessions.screen_hash END,
			attach_cmd  = CASE WHEN excluded.attach_cmd != '' THEN excluded.attach_cmd ELSE sessions.attach_cmd END,
			updated_at  = excluded.updated_at`,
		sess.ID, taskID, sess.ManagerKind, sess.ManagerEndpoint, sess.NativeID,
		sess.WorkerKind, sess.Title, sess.Cwd, sess.State, sess.ScreenHash, sess.AttachCmd,
		sess.UpdatedAt.UnixMilli(),
	)
	if err != nil {
		return Session{}, fmt.Errorf("upsert session: %w", err)
	}
	return s.GetSessionByNative(ctx, sess.ManagerKind, sess.ManagerEndpoint, sess.NativeID)
}

// GetSession fetches one session by Bridge session ID.
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, task_id, manager_kind, manager_endpoint, native_id,
		       worker_kind, title, cwd, state, screen_hash, attach_cmd, updated_at
		FROM sessions WHERE id = ?`, id)
	return scanSession(row)
}

// GetSessionByNative fetches one session by its backend identity triple.
func (s *Store) GetSessionByNative(ctx context.Context, managerKind, endpoint, nativeID string) (Session, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, task_id, manager_kind, manager_endpoint, native_id,
		       worker_kind, title, cwd, state, screen_hash, attach_cmd, updated_at
		FROM sessions
		WHERE manager_kind = ? AND manager_endpoint = ? AND native_id = ?`,
		managerKind, endpoint, nativeID)
	return scanSession(row)
}

// ListSessions returns sessions filtered optionally by taskID, ordered by updated_at descending.
func (s *Store) ListSessions(ctx context.Context, taskID string) ([]Session, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if taskID != "" {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, task_id, manager_kind, manager_endpoint, native_id,
			       worker_kind, title, cwd, state, screen_hash, attach_cmd, updated_at
			FROM sessions WHERE task_id = ? ORDER BY updated_at DESC`, taskID)
	} else {
		rows, err = s.db.QueryContext(ctx, `
			SELECT id, task_id, manager_kind, manager_endpoint, native_id,
			       worker_kind, title, cwd, state, screen_hash, attach_cmd, updated_at
			FROM sessions ORDER BY updated_at DESC`)
	}
	if err != nil {
		return nil, fmt.Errorf("list sessions: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Session
	for rows.Next() {
		sess, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sess)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate sessions: %w", err)
	}
	return out, nil
}

// UpdateSessionState updates the state and optional screen hash of a session.
func (s *Store) UpdateSessionState(ctx context.Context, id, state, screenHash string) error {
	res, err := s.db.ExecContext(ctx, `
		UPDATE sessions
		SET state = ?,
		    screen_hash = CASE WHEN ? != '' THEN ? ELSE screen_hash END,
		    updated_at = ?
		WHERE id = ?`, state, screenHash, screenHash, time.Now().UTC().UnixMilli(), id)
	if err != nil {
		return fmt.Errorf("update session state: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("session state rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// UpdateSessionScreenHash updates only the cached screen_hash without touching state.
func (s *Store) UpdateSessionScreenHash(ctx context.Context, id, screenHash string) error {
	if screenHash == "" {
		return nil
	}
	res, err := s.db.ExecContext(ctx, `UPDATE sessions SET screen_hash = ? WHERE id = ?`, screenHash, id)
	if err != nil {
		return fmt.Errorf("update session screen hash: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("session screen hash rows affected: %w", err)
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// AppendEvent inserts an event. If ev.IdempotencyKey is non-empty and already exists,
// it returns the existing event and duplicate=true without inserting a second row.
func (s *Store) AppendEvent(ctx context.Context, ev Event) (Event, bool, error) {
	if ev.CreatedAt.IsZero() {
		ev.CreatedAt = time.Now().UTC()
	}
	if ev.PayloadJSON == "" {
		ev.PayloadJSON = "{}"
	}

	if ev.IdempotencyKey != "" {
		existing, err := s.getEventByIdempotencyKey(ctx, ev.IdempotencyKey)
		if err == nil {
			return existing, true, nil
		}
		if !errors.Is(err, ErrNotFound) {
			return Event{}, false, err
		}
	}

	res, err := s.db.ExecContext(ctx, `
		INSERT INTO events (session_id, task_id, kind, payload_json, idempotency_key, created_at)
		VALUES (?, ?, ?, ?, ?, ?)`,
		nullString(ev.SessionID), nullString(ev.TaskID), ev.Kind, ev.PayloadJSON,
		nullString(ev.IdempotencyKey), ev.CreatedAt.UnixMilli(),
	)
	if err != nil {
		// Handle concurrent duplicate insert on idempotency_key cleanly.
		if ev.IdempotencyKey != "" {
			if existing, lookupErr := s.getEventByIdempotencyKey(ctx, ev.IdempotencyKey); lookupErr == nil {
				return existing, true, nil
			}
		}
		return Event{}, false, fmt.Errorf("insert event: %w", err)
	}
	seq, err := res.LastInsertId()
	if err != nil {
		return Event{}, false, fmt.Errorf("event last insert id: %w", err)
	}
	ev.Seq = seq
	return ev, false, nil
}

// DeleteEvent removes an event by sequence number (used to release a reserved idempotency_key on transient send failure).
func (s *Store) DeleteEvent(ctx context.Context, seq int64) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE seq = ?`, seq); err != nil {
		return fmt.Errorf("delete event %d: %w", seq, err)
	}
	return nil
}

// DeleteTask removes a task by ID (used to roll back an empty task when worker spawn fails).
func (s *Store) DeleteTask(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM tasks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete task %s: %w", id, err)
	}
	return nil
}

// MarkMissingSessionsExited reconciles non-terminal sessions on (managerKind, endpoint)
// that were last updated strictly before snapshotAt and are no longer reported by the backend.
func (s *Store) MarkMissingSessionsExited(ctx context.Context, managerKind, endpoint string, liveNativeIDs map[string]bool, snapshotAt time.Time) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, native_id
		FROM sessions
		WHERE manager_kind = ? AND manager_endpoint = ? AND state NOT IN ('exited', 'failed') AND updated_at < ?`,
		managerKind, endpoint, snapshotAt.UTC().UnixMilli())
	if err != nil {
		return fmt.Errorf("query live sessions for reconcile: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var staleIDs []string
	for rows.Next() {
		var id, nativeID string
		if err := rows.Scan(&id, &nativeID); err != nil {
			return fmt.Errorf("scan reconcile session: %w", err)
		}
		if !liveNativeIDs[nativeID] {
			staleIDs = append(staleIDs, id)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate reconcile sessions: %w", err)
	}
	now := time.Now().UTC().UnixMilli()
	for _, id := range staleIDs {
		if _, err := s.db.ExecContext(ctx, `UPDATE sessions SET state = 'exited', updated_at = ? WHERE id = ?`, now, id); err != nil {
			return fmt.Errorf("mark stale session %s exited: %w", id, err)
		}
	}
	return nil
}

// PruneOldRecords deletes events older than cutoff and orphaned terminal sessions older than cutoff.
func (s *Store) PruneOldRecords(ctx context.Context, cutoff time.Time) error {
	ms := cutoff.UTC().UnixMilli()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM events WHERE created_at < ?`, ms); err != nil {
		return fmt.Errorf("prune old events: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, `
		DELETE FROM sessions
		WHERE task_id IS NULL
		  AND state IN ('exited', 'failed')
		  AND updated_at < ?
		  AND id NOT IN (SELECT DISTINCT session_id FROM events WHERE session_id IS NOT NULL)`, ms); err != nil {
		return fmt.Errorf("prune old sessions: %w", err)
	}
	return nil
}

// ListEventsSince returns events with seq > afterSeq ordered ascending.
func (s *Store) ListEventsSince(ctx context.Context, afterSeq int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
		FROM events WHERE seq > ? ORDER BY seq ASC LIMIT ?`, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list events since %d: %w", afterSeq, err)
	}
	defer func() { _ = rows.Close() }()

	var out []Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate events: %w", err)
	}
	return out, nil
}

// ListSessionEvents returns up to limit most recent events for sessionID ordered chronologically.
func (s *Store) ListSessionEvents(ctx context.Context, sessionID string, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 15
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
		FROM (
			SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
			FROM events
			WHERE session_id = ?
			ORDER BY seq DESC
			LIMIT ?
		)
		ORDER BY seq ASC`, sessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("list session events %s: %w", sessionID, err)
	}
	defer func() { _ = rows.Close() }()

	var out []Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate session events: %w", err)
	}
	return out, nil
}

// MaxEventSeq returns the highest sequence number currently stored in events (0 when empty).
func (s *Store) MaxEventSeq(ctx context.Context) (int64, error) {
	var maxSeq sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT MAX(seq) FROM events`).Scan(&maxSeq); err != nil {
		return 0, fmt.Errorf("max event seq: %w", err)
	}
	return maxSeq.Int64, nil
}

// ListSpaceEvents returns events belonging to any session in sessionIDs or task in taskIDs.
// When afterSeq == 0, it returns the latest limit events ordered chronologically (seq ASC).
// When afterSeq > 0, it returns up to limit events with seq > afterSeq ordered ascending.
func (s *Store) ListSpaceEvents(ctx context.Context, sessionIDs, taskIDs []string, afterSeq int64, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 80
	}
	if limit > 200 {
		limit = 200
	}
	dedup := func(in []string) []string {
		seen := make(map[string]bool, len(in))
		out := make([]string, 0, len(in))
		for _, v := range in {
			v = strings.TrimSpace(v)
			if v == "" || seen[v] {
				continue
			}
			seen[v] = true
			out = append(out, v)
		}
		return out
	}
	sids := dedup(sessionIDs)
	tids := dedup(taskIDs)
	if len(sids) == 0 && len(tids) == 0 {
		return nil, nil
	}

	var (
		clauses []string
		args    []any
	)
	if len(sids) > 0 {
		ph := make([]string, len(sids))
		for i, id := range sids {
			ph[i] = "?"
			args = append(args, id)
		}
		clauses = append(clauses, "session_id IN ("+strings.Join(ph, ",")+")")
	}
	if len(tids) > 0 {
		ph := make([]string, len(tids))
		for i, id := range tids {
			ph[i] = "?"
			args = append(args, id)
		}
		clauses = append(clauses, "task_id IN ("+strings.Join(ph, ",")+")")
	}
	scopeWhere := "(" + strings.Join(clauses, " OR ") + ")"

	var query string
	if afterSeq <= 0 {
		args = append(args, limit)
		query = `
			SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
			FROM (
				SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
				FROM events
				WHERE ` + scopeWhere + `
				ORDER BY seq DESC
				LIMIT ?
			)
			ORDER BY seq ASC`
	} else {
		args = append(args, afterSeq, limit)
		query = `
			SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
			FROM events
			WHERE ` + scopeWhere + ` AND seq > ?
			ORDER BY seq ASC
			LIMIT ?`
	}

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list space events: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var out []Event
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate space events: %w", err)
	}
	return out, nil
}

func (s *Store) getEventByIdempotencyKey(ctx context.Context, key string) (Event, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT seq, session_id, task_id, kind, payload_json, idempotency_key, created_at
		FROM events WHERE idempotency_key = ?`, key)
	return scanEvent(row)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(r rowScanner) (Task, error) {
	var (
		t                    Task
		createdMs, updatedMs int64
	)
	if err := r.Scan(&t.ID, &t.Title, &t.Goal, &t.WorkspaceDir, &t.Status,
		&t.HandoffSummary, &t.LastUserAgent, &t.PlanJSON, &createdMs, &updatedMs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrNotFound
		}
		return Task{}, fmt.Errorf("scan task: %w", err)
	}
	t.CreatedAt = time.UnixMilli(createdMs).UTC()
	t.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	return t, nil
}

func scanSession(r rowScanner) (Session, error) {
	var (
		sess      Session
		taskID    sql.NullString
		updatedMs int64
	)
	if err := r.Scan(&sess.ID, &taskID, &sess.ManagerKind, &sess.ManagerEndpoint, &sess.NativeID,
		&sess.WorkerKind, &sess.Title, &sess.Cwd, &sess.State, &sess.ScreenHash, &sess.AttachCmd, &updatedMs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Session{}, ErrNotFound
		}
		return Session{}, fmt.Errorf("scan session: %w", err)
	}
	sess.TaskID = taskID.String
	sess.UpdatedAt = time.UnixMilli(updatedMs).UTC()
	return sess, nil
}

func scanEvent(r rowScanner) (Event, error) {
	var (
		ev        Event
		sessionID sql.NullString
		taskID    sql.NullString
		idemKey   sql.NullString
		createdMs int64
	)
	if err := r.Scan(&ev.Seq, &sessionID, &taskID, &ev.Kind, &ev.PayloadJSON, &idemKey, &createdMs); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Event{}, ErrNotFound
		}
		return Event{}, fmt.Errorf("scan event: %w", err)
	}
	ev.SessionID = sessionID.String
	ev.TaskID = taskID.String
	ev.IdempotencyKey = idemKey.String
	ev.CreatedAt = time.UnixMilli(createdMs).UTC()
	return ev, nil
}

func nullString(s string) sql.NullString {
	if s == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: s, Valid: true}
}
