// Package task runs organize jobs in the background: it queues folders a
// user selected in the frontend, works through them with a small pool of
// workers, persists progress so the UI can poll it, and supports
// cancellation that always finishes the file currently in flight before
// stopping (so a cancelled job never leaves a half-unzipped archive).
package task

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/organizer"
	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/scanner"
	"github.com/Coolknight/Mangarium/internal/store"
)

// seriesCacheTTL controls how long a resolved provider lookup is reused
// before Manager fetches fresh data again for the same series.
const seriesCacheTTL = 24 * time.Hour

// Manager owns the background worker pool. Tasks themselves live in the
// SQLite store, not in memory, so an unclean restart doesn't lose the
// queue — Start() recovers anything that was mid-flight.
type Manager struct {
	store     *store.Store
	providers *providers.Registry

	numWorkers int
	wake       chan struct{}
	shutdown   chan struct{}
	stopOnce   sync.Once
	wg         sync.WaitGroup

	mu              sync.Mutex
	cancelRequested map[string]bool
}

// NewManager builds a task manager. numWorkers controls how many folders
// can be organized concurrently; 2 is a reasonable default that keeps
// disk/network contention low while still making progress on a library of
// thousands of series faster than one-at-a-time.
func NewManager(st *store.Store, reg *providers.Registry, numWorkers int) *Manager {
	if numWorkers < 1 {
		numWorkers = 1
	}
	return &Manager{
		store:           st,
		providers:       reg,
		numWorkers:      numWorkers,
		wake:            make(chan struct{}, 64),
		shutdown:        make(chan struct{}),
		cancelRequested: map[string]bool{},
	}
}

// Start recovers any task interrupted by an unclean shutdown and launches
// the worker pool. Re-running Organize on an already-correctly-organized
// folder is a safe no-op (renaming a file to its own name, or rewriting an
// already-correct ComicInfo.xml, changes nothing), so recovery is just "set
// it back to pending and let a worker pick it up again".
func (m *Manager) Start() {
	if err := m.store.ResetRunningTasksToPending(); err != nil {
		slog.Error("task: reset running tasks on startup", "err", err)
	}
	for i := 0; i < m.numWorkers; i++ {
		m.wg.Add(1)
		go m.worker()
	}
	m.wakeUp()
}

// Stop signals every worker to finish its current file and exit, then
// blocks until they do.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() { close(m.shutdown) })
	m.wg.Wait()
}

// Enqueue queues a folder to be organized and returns its new task
// (status "pending"). Enqueue can be called for thousands of folders in a
// row — each just becomes a row in SQLite, so memory use doesn't grow with
// queue depth.
func (m *Manager) Enqueue(folderPath string) (*model.Task, error) {
	t := model.Task{
		ID:         uuid.NewString(),
		FolderPath: folderPath,
		Status:     model.TaskPending,
		CreatedAt:  time.Now().UTC(),
	}
	if err := m.store.SaveTask(t); err != nil {
		return nil, fmt.Errorf("task: enqueue %q: %w", folderPath, err)
	}
	m.wakeUp()
	return &t, nil
}

// Cancel requests a task stop. A still-pending task is cancelled
// immediately since no file has been touched yet. A running task is
// flagged "cancelling": the worker keeps finishing the archive it's
// currently rewriting/moving and checks the flag only between files, so
// the folder is always left in a consistent state — just possibly only
// partially reorganized.
func (m *Manager) Cancel(taskID string) error {
	t, err := m.store.GetTask(taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task: %s not found", taskID)
	}

	switch t.Status {
	case model.TaskPending:
		now := time.Now().UTC()
		t.Status = model.TaskCancelled
		t.FinishedAt = &now
		return m.store.SaveTask(*t)
	case model.TaskRunning, model.TaskCancelling:
		m.mu.Lock()
		m.cancelRequested[taskID] = true
		m.mu.Unlock()
		t.Status = model.TaskCancelling
		return m.store.SaveTask(*t)
	default:
		return fmt.Errorf("task: %s is already %s, nothing to cancel", taskID, t.Status)
	}
}

// Delete removes a finished task and its log from the store. Deleting an
// active task isn't allowed - it has to be cancelled first, since a
// pending/running/cancelling worker keeps calling SaveTask on it, which
// would just silently re-insert the row out from under a "deleted" task.
func (m *Manager) Delete(taskID string) error {
	t, err := m.store.GetTask(taskID)
	if err != nil {
		return err
	}
	if t == nil {
		return fmt.Errorf("task: %s not found", taskID)
	}
	switch t.Status {
	case model.TaskPending, model.TaskRunning, model.TaskCancelling:
		return fmt.Errorf("task: %s is still %s - cancel it before removing", taskID, t.Status)
	}
	return m.store.DeleteTask(taskID)
}

// DeleteFinished removes every task that isn't still pending, running, or
// cancelling, and reports how many were removed.
func (m *Manager) DeleteFinished() (int64, error) {
	return m.store.DeleteFinishedTasks()
}

func (m *Manager) List() ([]model.Task, error)                  { return m.store.ListTasks() }
func (m *Manager) Get(id string) (*model.Task, error)           { return m.store.GetTask(id) }
func (m *Manager) Logs(id string) ([]model.TaskLogEntry, error) { return m.store.GetLogs(id) }

func (m *Manager) isCancelRequested(taskID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cancelRequested[taskID]
}

func (m *Manager) clearCancelRequested(taskID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.cancelRequested, taskID)
}

func (m *Manager) wakeUp() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// worker pulls tasks from the store until none are pending, then waits to
// be woken by Enqueue/Cancel or a periodic safety-net tick (in case a wake
// signal was ever dropped) before looking again.
func (m *Manager) worker() {
	defer m.wg.Done()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-m.shutdown:
			return
		case <-m.wake:
		case <-ticker.C:
		}

		for {
			select {
			case <-m.shutdown:
				return
			default:
			}

			t, err := m.store.ClaimNextPendingTask()
			if err != nil {
				slog.Error("task: claim next pending task", "err", err)
				break
			}
			if t == nil {
				break
			}
			m.run(t)
		}
	}
}

// run executes one task end to end: scan the folder, resolve metadata (if
// the folder has a provider tag), organize, and persist the final status.
func (m *Manager) run(t *model.Task) {
	defer m.clearCancelRequested(t.ID)

	log := func(e organizer.ProgressEvent) {
		if err := m.store.AppendLog(model.TaskLogEntry{
			TaskID: t.ID, Timestamp: time.Now().UTC(), Kind: string(e.Kind), Message: e.Message, File: e.File,
		}); err != nil {
			slog.Error("task: append log", "task", t.ID, "err", err)
		}
		if e.Kind == organizer.EventFile {
			t.ProcessedFiles++
			t.CurrentFile = e.File
			if err := m.store.SaveTask(*t); err != nil {
				slog.Error("task: save progress", "task", t.ID, "err", err)
			}
		}
	}

	sf, err := scanner.ScanSeriesFolder(t.FolderPath)
	if err != nil {
		m.finish(t, model.TaskFailed, fmt.Sprintf("scan folder: %v", err))
		return
	}
	t.SeriesTitle = sf.CleanTitle
	t.TotalFiles = countArchives(sf.Files)
	if err := m.store.SaveTask(*t); err != nil {
		slog.Error("task: save initial scan result", "task", t.ID, "err", err)
	}

	var md *model.SeriesMetadata
	switch {
	case sf.Ref == nil:
		log(organizer.ProgressEvent{Kind: organizer.EventWarning,
			Message: `no "{Provider-ID}" tag found in the folder name (e.g. "Dragon Ball {AniList-223}"); organizing by filename only, no metadata or poster will be added`})
	default:
		md, err = m.resolveMetadata(*sf.Ref)
		if err != nil {
			log(organizer.ProgressEvent{Kind: organizer.EventWarning,
				Message: fmt.Sprintf("metadata lookup failed (%v); organizing by filename only", err)})
		} else {
			log(organizer.ProgressEvent{Kind: organizer.EventInfo, Message: fmt.Sprintf("resolved series metadata: %q", md.Title)})
			// A successful lookup can still have partial gaps - e.g.
			// MangaDex's volume/chapter aggregate call failing while the
			// main series lookup succeeds. Surface those instead of
			// leaving the log looking clean while volumes silently don't
			// get grouped.
			for _, w := range md.Warnings {
				log(organizer.ProgressEvent{Kind: organizer.EventWarning, Message: w})
			}
		}
	}

	shouldStop := func() bool { return m.isCancelRequested(t.ID) }
	finalPath, err := organizer.Organize(context.Background(), sf, md, organizer.DefaultOptions(), log, shouldStop)
	t.FolderPath = finalPath

	switch {
	case err == organizer.ErrStopped:
		m.finish(t, model.TaskCancelled, "")
	case err != nil:
		m.finish(t, model.TaskFailed, err.Error())
	default:
		if sig, sigErr := scanner.ComputeFolderSignature(finalPath); sigErr == nil {
			if err := m.store.SaveOrganizedSignature(finalPath, sig); err != nil {
				slog.Warn("task: save organized signature", "task", t.ID, "err", err)
			}
		} else {
			slog.Warn("task: compute organized signature", "task", t.ID, "err", sigErr)
		}
		status, msg := completionStatus(t.TotalFiles, t.ProcessedFiles)
		m.finish(t, status, msg)
	}
}

// failureRatioThreshold is the fraction of a task's files that must have
// failed to organize before the whole task is reported "failed" rather
// than "completed with warnings". Organize() itself never aborts on a
// per-file error (a bad chapter shouldn't block the rest of the series),
// so without this the task status stayed "completed" even when half the
// archives never got touched - the log had the errors, but nothing in the
// task list said so at a glance.
const failureRatioThreshold = 0.25

// completionStatus turns a non-cancelled, non-hard-error run's file counts
// into the right terminal status. A file only ever counts as "processed"
// after it's fully moved into place (see the EventFile handling in run's
// log closure), so totalFiles-processedFiles is exactly the count of
// files Organize logged an EventError for and moved on from.
func completionStatus(totalFiles, processedFiles int) (model.TaskStatus, string) {
	failed := totalFiles - processedFiles
	if failed <= 0 || totalFiles == 0 {
		return model.TaskCompleted, ""
	}
	msg := fmt.Sprintf("%d of %d files failed to organize - see the log for details", failed, totalFiles)
	if float64(failed)/float64(totalFiles) < failureRatioThreshold {
		return model.TaskCompletedWithWarnings, msg
	}
	return model.TaskFailed, msg
}

// IsOrganized reports whether folderPath's contents still match what was
// recorded the last time it was successfully organized. The common case -
// a folder that was never organized - costs a single indexed lookup with
// no filesystem access; the recursive walk to compare contents only runs
// for folders that already have a recorded signature.
func (m *Manager) IsOrganized(folderPath string) bool {
	want, err := m.store.GetOrganizedSignature(folderPath)
	if err != nil || want == nil {
		return false
	}
	got, err := scanner.ComputeFolderSignature(folderPath)
	if err != nil {
		return false
	}
	if got.Equal(*want) {
		return true
	}
	// Contents changed since organize last ran (a new chapter dropped in,
	// a file removed, etc.) - drop the stale record instead of leaving it
	// to be recomputed and re-rejected on every future browse.
	_ = m.store.DeleteOrganizedSignature(folderPath)
	return false
}

func (m *Manager) resolveMetadata(ref model.SeriesRef) (*model.SeriesMetadata, error) {
	// The len(Warnings) == 0 check also self-heals a cache entry that was
	// already written with a gap by a run before this check existed - it
	// just gets treated as a cache miss and re-fetched, no manual cache
	// clearing required.
	if cached, err := m.store.GetCachedSeries(ref, seriesCacheTTL); err == nil && cached != nil && len(cached.Warnings) == 0 {
		return cached, nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	md, err := m.providers.Fetch(ctx, ref)
	if err != nil {
		return nil, err
	}
	// Don't cache a partial result for a full day just because it still
	// counts as a "successful" lookup - a warning means something (e.g.
	// MangaDex's volume/chapter aggregate call) didn't come back, and a
	// transient failure like that deserves a fresh attempt next run, not
	// 24 hours of replaying the same gap.
	if len(md.Warnings) == 0 {
		if err := m.store.CacheSeries(*md); err != nil {
			slog.Warn("task: cache series metadata", "ref", ref, "err", err)
		}
	}
	return md, nil
}

func (m *Manager) finish(t *model.Task, status model.TaskStatus, errMsg string) {
	now := time.Now().UTC()
	t.Status = status
	t.Error = errMsg
	t.FinishedAt = &now
	if err := m.store.SaveTask(*t); err != nil {
		slog.Error("task: save final status", "task", t.ID, "err", err)
	}
}

func countArchives(files []model.ParsedFile) int {
	n := 0
	for _, f := range files {
		if f.Kind == model.FileKindChapterArchive || f.Kind == model.FileKindVolumeArchive {
			n++
		}
	}
	return n
}
