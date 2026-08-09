// Package store persists tasks, their progress logs, cached provider
// metadata, and simple key/value config in a single SQLite file, so
// Mangarium survives container restarts without losing track of running or
// queued organize jobs.
package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go driver, registers itself as "sqlite"

	"github.com/Coolknight/Mangarium/internal/model"
)

const schema = `
CREATE TABLE IF NOT EXISTS tasks (
	id              TEXT PRIMARY KEY,
	folder_path     TEXT NOT NULL,
	series_title    TEXT NOT NULL DEFAULT '',
	status          TEXT NOT NULL,
	error           TEXT NOT NULL DEFAULT '',
	total_files     INTEGER NOT NULL DEFAULT 0,
	processed_files INTEGER NOT NULL DEFAULT 0,
	current_file    TEXT NOT NULL DEFAULT '',
	created_at      TEXT NOT NULL,
	started_at      TEXT,
	finished_at     TEXT
);
CREATE INDEX IF NOT EXISTS idx_tasks_status_created ON tasks(status, created_at);

CREATE TABLE IF NOT EXISTS task_logs (
	id        INTEGER PRIMARY KEY AUTOINCREMENT,
	task_id   TEXT NOT NULL,
	timestamp TEXT NOT NULL,
	kind      TEXT NOT NULL,
	message   TEXT NOT NULL,
	file      TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_task_logs_task_id ON task_logs(task_id, id);

CREATE TABLE IF NOT EXISTS series_cache (
	provider       TEXT NOT NULL,
	ref_id         TEXT NOT NULL,
	metadata       TEXT NOT NULL,
	fetched_at     TEXT NOT NULL,
	schema_version INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (provider, ref_id)
);

CREATE TABLE IF NOT EXISTS config (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS organized_folders (
	folder_path  TEXT PRIMARY KEY,
	file_count   INTEGER NOT NULL,
	total_size   INTEGER NOT NULL,
	max_mod_time TEXT NOT NULL,
	organized_at TEXT NOT NULL
);
`

const timeFormat = time.RFC3339Nano

// seriesCacheSchemaVersion is bumped whenever a change means an old cached
// JSON blob is no longer a complete substitute for a live fetch - either a
// new field organize.go now depends on (like ChapterVolumes originally),
// or an existing field's meaning got more complete (like MangaDex's
// ChapterVolumes now including chapters previously omitted by
// GET /manga/{id}/aggregate unless includeUnavailable=1 is set - the
// pre-fix JSON has the field, just an incomplete one, indistinguishable
// from a legitimately-sparse series without a version bump). GetCachedSeries
// only ever returns a hit for a row stamped with the CURRENT version -
// anything older is treated as a cache miss so it gets re-fetched instead
// of silently replaying a stale snapshot for up to seriesCacheTTL. Bump
// this again the next time a fetched field's completeness changes.
const seriesCacheSchemaVersion = 2

// Store wraps the SQLite database. A single *sql.DB with MaxOpenConns(1) is
// used deliberately: SQLite only supports one writer at a time anyway, and
// capping the pool at one connection avoids "database is locked" errors
// from concurrent goroutines without needing an external mutex.
type Store struct {
	db *sql.DB
}

// Open creates (if needed) and opens the SQLite database at path.
func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("store: open %q: %w", path, err)
	}
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: apply schema: %w", err)
	}
	// CREATE TABLE IF NOT EXISTS above only creates series_cache.schema_version
	// on a brand-new database - a database from before this column existed
	// needs it added explicitly. Ignore the error: it only ever fails with
	// "duplicate column name" once this has already run once.
	db.Exec(`ALTER TABLE series_cache ADD COLUMN schema_version INTEGER NOT NULL DEFAULT 0`)

	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// SaveTask inserts or fully updates a task row (upsert on ID).
func (s *Store) SaveTask(t model.Task) error {
	_, err := s.db.Exec(`
		INSERT INTO tasks (id, folder_path, series_title, status, error, total_files, processed_files, current_file, created_at, started_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET
			folder_path = excluded.folder_path,
			series_title = excluded.series_title,
			status = excluded.status,
			error = excluded.error,
			total_files = excluded.total_files,
			processed_files = excluded.processed_files,
			current_file = excluded.current_file,
			started_at = excluded.started_at,
			finished_at = excluded.finished_at
	`,
		t.ID, t.FolderPath, t.SeriesTitle, string(t.Status), t.Error, t.TotalFiles, t.ProcessedFiles, t.CurrentFile,
		t.CreatedAt.Format(timeFormat), formatTimePtr(t.StartedAt), formatTimePtr(t.FinishedAt),
	)
	if err != nil {
		return fmt.Errorf("store: save task %s: %w", t.ID, err)
	}
	return nil
}

// GetTask returns a task by ID, or (nil, nil) if it doesn't exist.
func (s *Store) GetTask(id string) (*model.Task, error) {
	row := s.db.QueryRow(`SELECT id, folder_path, series_title, status, error, total_files, processed_files, current_file, created_at, started_at, finished_at FROM tasks WHERE id = ?`, id)
	t, err := scanTask(row)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get task %s: %w", id, err)
	}
	return t, nil
}

// ListTasks returns every task, most recently created first.
func (s *Store) ListTasks() ([]model.Task, error) {
	rows, err := s.db.Query(`SELECT id, folder_path, series_title, status, error, total_files, processed_files, current_file, created_at, started_at, finished_at FROM tasks ORDER BY created_at DESC`)
	if err != nil {
		return nil, fmt.Errorf("store: list tasks: %w", err)
	}
	defer rows.Close()

	// Non-nil even when empty: encoding/json marshals a nil slice as
	// `null`, and the frontend calls .filter()/.map() on this straight
	// away - a `null` response crashes the whole React tree (no error
	// boundary), which is exactly what happens with zero tasks queued.
	out := []model.Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, fmt.Errorf("store: scan task row: %w", err)
		}
		out = append(out, *t)
	}
	return out, rows.Err()
}

// ClaimNextPendingTask atomically picks the oldest pending task and marks
// it running, so multiple worker goroutines never grab the same task. It
// returns (nil, nil) when there's nothing pending.
func (s *Store) ClaimNextPendingTask() (*model.Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("store: begin claim tx: %w", err)
	}
	defer tx.Rollback()

	var id string
	err = tx.QueryRow(`SELECT id FROM tasks WHERE status = ? ORDER BY created_at ASC LIMIT 1`, string(model.TaskPending)).Scan(&id)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: find pending task: %w", err)
	}

	now := time.Now().UTC().Format(timeFormat)
	res, err := tx.Exec(`UPDATE tasks SET status = ?, started_at = ? WHERE id = ? AND status = ?`,
		string(model.TaskRunning), now, id, string(model.TaskPending))
	if err != nil {
		return nil, fmt.Errorf("store: claim task %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		// Lost a race with another claimer (shouldn't happen with
		// MaxOpenConns(1), but stay defensive); caller will just poll again.
		return nil, nil
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("store: commit claim: %w", err)
	}
	return s.GetTask(id)
}

// ResetRunningTasksToPending is called once at startup to recover tasks
// that were mid-flight when the process was previously killed. Organize is
// safe to re-run from scratch (renaming/writing an already-correct file is
// a no-op), so simply re-queuing is enough.
func (s *Store) ResetRunningTasksToPending() error {
	_, err := s.db.Exec(`UPDATE tasks SET status = ?, started_at = NULL WHERE status = ?`,
		string(model.TaskPending), string(model.TaskRunning))
	if err != nil {
		return fmt.Errorf("store: reset running tasks: %w", err)
	}
	return nil
}

// DeleteTask removes a single task and its log lines. Callers are
// responsible for only calling this on a task that isn't still
// pending/running/cancelling - see task.Manager.Delete's guard.
func (s *Store) DeleteTask(id string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("store: begin delete task tx: %w", err)
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`DELETE FROM task_logs WHERE task_id = ?`, id); err != nil {
		return fmt.Errorf("store: delete logs for task %s: %w", id, err)
	}
	if _, err := tx.Exec(`DELETE FROM tasks WHERE id = ?`, id); err != nil {
		return fmt.Errorf("store: delete task %s: %w", id, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit delete task %s: %w", id, err)
	}
	return nil
}

// DeleteFinishedTasks removes every task that isn't pending, running, or
// cancelling (and their log lines), returning how many task rows were
// removed. Backs the "clear finished" bulk action in the UI.
func (s *Store) DeleteFinishedTasks() (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("store: begin delete finished tasks tx: %w", err)
	}
	defer tx.Rollback()

	const activeFilter = `status NOT IN (?, ?, ?)`
	activeArgs := []any{string(model.TaskPending), string(model.TaskRunning), string(model.TaskCancelling)}

	if _, err := tx.Exec(`DELETE FROM task_logs WHERE task_id IN (SELECT id FROM tasks WHERE `+activeFilter+`)`, activeArgs...); err != nil {
		return 0, fmt.Errorf("store: delete logs for finished tasks: %w", err)
	}
	res, err := tx.Exec(`DELETE FROM tasks WHERE `+activeFilter, activeArgs...)
	if err != nil {
		return 0, fmt.Errorf("store: delete finished tasks: %w", err)
	}
	n, _ := res.RowsAffected()
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("store: commit delete finished tasks: %w", err)
	}
	return n, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanTask(row rowScanner) (*model.Task, error) {
	var (
		t                     model.Task
		status                string
		createdAt             string
		startedAt, finishedAt sql.NullString
	)
	if err := row.Scan(&t.ID, &t.FolderPath, &t.SeriesTitle, &status, &t.Error, &t.TotalFiles, &t.ProcessedFiles, &t.CurrentFile, &createdAt, &startedAt, &finishedAt); err != nil {
		return nil, err
	}
	t.Status = model.TaskStatus(status)
	t.CreatedAt, _ = time.Parse(timeFormat, createdAt)
	if startedAt.Valid {
		if ts, err := time.Parse(timeFormat, startedAt.String); err == nil {
			t.StartedAt = &ts
		}
	}
	if finishedAt.Valid {
		if ts, err := time.Parse(timeFormat, finishedAt.String); err == nil {
			t.FinishedAt = &ts
		}
	}
	return &t, nil
}

func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.Format(timeFormat)
}

// AppendLog adds one log line for a task.
func (s *Store) AppendLog(e model.TaskLogEntry) error {
	_, err := s.db.Exec(`INSERT INTO task_logs (task_id, timestamp, kind, message, file) VALUES (?, ?, ?, ?, ?)`,
		e.TaskID, e.Timestamp.Format(timeFormat), e.Kind, e.Message, e.File)
	if err != nil {
		return fmt.Errorf("store: append log for task %s: %w", e.TaskID, err)
	}
	return nil
}

// GetLogs returns every log line for a task, oldest first.
func (s *Store) GetLogs(taskID string) ([]model.TaskLogEntry, error) {
	rows, err := s.db.Query(`SELECT id, task_id, timestamp, kind, message, file FROM task_logs WHERE task_id = ? ORDER BY id ASC`, taskID)
	if err != nil {
		return nil, fmt.Errorf("store: get logs for task %s: %w", taskID, err)
	}
	defer rows.Close()

	// Non-nil even when empty - see the comment in ListTasks for why.
	out := []model.TaskLogEntry{}
	for rows.Next() {
		var e model.TaskLogEntry
		var ts string
		if err := rows.Scan(&e.ID, &e.TaskID, &ts, &e.Kind, &e.Message, &e.File); err != nil {
			return nil, fmt.Errorf("store: scan log row: %w", err)
		}
		e.Timestamp, _ = time.Parse(timeFormat, ts)
		out = append(out, e)
	}
	return out, rows.Err()
}

// CacheSeries stores a resolved provider lookup so repeat organize runs
// (e.g. re-running after adding new chapters) don't re-hit the API.
func (s *Store) CacheSeries(md model.SeriesMetadata) error {
	data, err := json.Marshal(md)
	if err != nil {
		return fmt.Errorf("store: marshal series metadata: %w", err)
	}
	_, err = s.db.Exec(`
		INSERT INTO series_cache (provider, ref_id, metadata, fetched_at, schema_version) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(provider, ref_id) DO UPDATE SET metadata = excluded.metadata, fetched_at = excluded.fetched_at, schema_version = excluded.schema_version
	`, string(md.Ref.Provider), md.Ref.ID, string(data), time.Now().UTC().Format(timeFormat), seriesCacheSchemaVersion)
	if err != nil {
		return fmt.Errorf("store: cache series %s/%s: %w", md.Ref.Provider, md.Ref.ID, err)
	}
	return nil
}

// GetCachedSeries returns a cached lookup if one exists and is younger than
// maxAge. It returns (nil, nil) on a cache miss or stale entry — that's not
// an error, just a signal to the caller to hit the provider API instead.
func (s *Store) GetCachedSeries(ref model.SeriesRef, maxAge time.Duration) (*model.SeriesMetadata, error) {
	var data, fetchedAt string
	err := s.db.QueryRow(`SELECT metadata, fetched_at FROM series_cache WHERE provider = ? AND ref_id = ? AND schema_version = ?`,
		string(ref.Provider), ref.ID, seriesCacheSchemaVersion).Scan(&data, &fetchedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get cached series %s/%s: %w", ref.Provider, ref.ID, err)
	}
	fetched, err := time.Parse(timeFormat, fetchedAt)
	if err != nil || time.Since(fetched) > maxAge {
		return nil, nil
	}
	var md model.SeriesMetadata
	if err := json.Unmarshal([]byte(data), &md); err != nil {
		return nil, fmt.Errorf("store: unmarshal cached series: %w", err)
	}
	return &md, nil
}

// GetConfig returns a stored config value, or ("", false, nil) if unset.
func (s *Store) GetConfig(key string) (string, bool, error) {
	var value string
	err := s.db.QueryRow(`SELECT value FROM config WHERE key = ?`, key).Scan(&value)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("store: get config %q: %w", key, err)
	}
	return value, true, nil
}

// SetConfig upserts a config value.
func (s *Store) SetConfig(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO config (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("store: set config %q: %w", key, err)
	}
	return nil
}

// SaveOrganizedSignature records folderPath's contents signature right
// after a successful organize run, so the library view can show it as
// already organized until something changes the folder from outside
// Mangarium.
func (s *Store) SaveOrganizedSignature(folderPath string, sig model.FolderSignature) error {
	_, err := s.db.Exec(`
		INSERT INTO organized_folders (folder_path, file_count, total_size, max_mod_time, organized_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(folder_path) DO UPDATE SET file_count = excluded.file_count, total_size = excluded.total_size, max_mod_time = excluded.max_mod_time, organized_at = excluded.organized_at
	`, folderPath, sig.FileCount, sig.TotalSize, sig.MaxModTime.Format(timeFormat), time.Now().UTC().Format(timeFormat))
	if err != nil {
		return fmt.Errorf("store: save organized signature for %q: %w", folderPath, err)
	}
	return nil
}

// GetOrganizedSignature returns the signature recorded the last time
// folderPath was successfully organized, or (nil, nil) if it never was (or
// the record was since cleared).
func (s *Store) GetOrganizedSignature(folderPath string) (*model.FolderSignature, error) {
	var sig model.FolderSignature
	var maxModTime string
	err := s.db.QueryRow(`SELECT file_count, total_size, max_mod_time FROM organized_folders WHERE folder_path = ?`, folderPath).
		Scan(&sig.FileCount, &sig.TotalSize, &maxModTime)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: get organized signature for %q: %w", folderPath, err)
	}
	sig.MaxModTime, _ = time.Parse(timeFormat, maxModTime)
	return &sig, nil
}

// DeleteOrganizedSignature clears any recorded organize state for
// folderPath. Called when its current contents no longer match the
// recorded signature, so a folder touched from outside Mangarium doesn't
// keep paying the walk cost every browse comparing against data that'll
// never match again.
func (s *Store) DeleteOrganizedSignature(folderPath string) error {
	_, err := s.db.Exec(`DELETE FROM organized_folders WHERE folder_path = ?`, folderPath)
	if err != nil {
		return fmt.Errorf("store: delete organized signature for %q: %w", folderPath, err)
	}
	return nil
}
