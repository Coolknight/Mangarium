package task

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/providers"
	"github.com/Coolknight/Mangarium/internal/store"
)

// fakeProvider lets tests control exactly what metadata (and warnings) a
// lookup returns, without hitting a real provider API.
type fakeProvider struct {
	name  model.ProviderName
	fetch func(ctx context.Context, id string) (*model.SeriesMetadata, error)
}

func (f *fakeProvider) Name() model.ProviderName { return f.name }
func (f *fakeProvider) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	return f.fetch(ctx, id)
}
func (f *fakeProvider) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	return nil, nil
}

func newTestManager(t *testing.T) (*Manager, *store.Store) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	m := NewManager(st, providers.NewRegistry(nil), 2)
	return m, st
}

func createZip(t *testing.T, path string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	w, _ := zw.Create("001.jpg")
	w.Write([]byte("x"))
	zw.Close()
	f.Close()
}

func waitForStatus(t *testing.T, m *Manager, taskID string, want model.TaskStatus, timeout time.Duration) *model.Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := m.Get(taskID)
		if err != nil {
			t.Fatal(err)
		}
		if task != nil && task.Status == want {
			return task
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := m.Get(taskID)
	t.Fatalf("task %s did not reach status %q within %s, last seen: %+v", taskID, want, timeout, task)
	return nil
}

func TestRunSurfacesProviderWarnings(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Wistoria {AniList-1}")
	os.MkdirAll(seriesDir, 0o755)
	createZip(t, filepath.Join(seriesDir, "capitulo-1.cbz"))

	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	calls := 0
	reg := providers.NewRegistry(nil)
	reg.Register(&fakeProvider{
		name: model.ProviderAniList,
		fetch: func(ctx context.Context, id string) (*model.SeriesMetadata, error) {
			calls++
			return &model.SeriesMetadata{
				Ref:      model.SeriesRef{Provider: model.ProviderAniList, ID: id},
				Title:    "Wistoria",
				Warnings: []string{"could not fetch volume/chapter data: simulated failure"},
			}, nil
		},
	})

	m := NewManager(st, reg, 1)
	m.Start()
	defer m.Stop()

	task, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, m, task.ID, model.TaskCompleted, 5*time.Second)

	logs, err := m.Logs(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, l := range logs {
		if l.Kind == "warning" && l.Message == "could not fetch volume/chapter data: simulated failure" {
			found = true
		}
	}
	if !found {
		t.Errorf("expected the provider's warning to appear in the task log, got: %+v", logs)
	}

	// A second task on the same folder must trigger a fresh fetch, not
	// reuse a cached result - a warned lookup should never be cached, or
	// the same gap would silently persist for a full day.
	task2, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, m, task2.ID, model.TaskCompleted, 5*time.Second)
	if calls != 2 {
		t.Errorf("provider was called %d times, want 2 (a warned result must not be cached)", calls)
	}
}

func TestEnqueueAndRunWithoutProviderTag(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Untagged Series")
	os.MkdirAll(seriesDir, 0o755)
	createZip(t, filepath.Join(seriesDir, "c001.cbz"))
	createZip(t, filepath.Join(seriesDir, "c002.cbz"))

	m, _ := newTestManager(t)
	m.Start()
	defer m.Stop()

	task, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	final := waitForStatus(t, m, task.ID, model.TaskCompleted, 5*time.Second)
	if final.ProcessedFiles != 2 {
		t.Errorf("ProcessedFiles = %d, want 2", final.ProcessedFiles)
	}

	if _, err := os.Stat(filepath.Join(seriesDir, "Chapter 001.cbz")); err != nil {
		t.Errorf("expected renamed Chapter 001.cbz: %v", err)
	}

	logs, err := m.Logs(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	foundNoTagWarning := false
	for _, l := range logs {
		if l.Kind == "warning" {
			foundNoTagWarning = true
		}
	}
	if !foundNoTagWarning {
		t.Error("expected a warning log entry about the missing provider tag")
	}
}

func TestIsOrganizedTracksFolderState(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Untagged Series")
	os.MkdirAll(seriesDir, 0o755)
	createZip(t, filepath.Join(seriesDir, "c001.cbz"))

	m, _ := newTestManager(t)

	if m.IsOrganized(seriesDir) {
		t.Fatal("a folder that was never organized should not report as organized")
	}

	m.Start()
	defer m.Stop()

	task, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	waitForStatus(t, m, task.ID, model.TaskCompleted, 5*time.Second)

	if !m.IsOrganized(seriesDir) {
		t.Fatal("expected the folder to report as organized right after a successful run")
	}

	// Drop a new file into the folder from outside Mangarium - the
	// recorded signature should no longer match, and should self-heal
	// (stop being reported organized) rather than staying stuck.
	createZip(t, filepath.Join(seriesDir, "c002.cbz"))
	if m.IsOrganized(seriesDir) {
		t.Error("expected IsOrganized to report false once the folder's contents changed")
	}
}

func TestCompletionStatus(t *testing.T) {
	cases := []struct {
		name             string
		total, processed int
		wantStatus       model.TaskStatus
		wantMessage      bool
	}{
		{"no files at all", 0, 0, model.TaskCompleted, false},
		{"everything succeeded", 10, 10, model.TaskCompleted, false},
		{"just under the threshold is a warning", 5, 4, model.TaskCompletedWithWarnings, true}, // 1/5 = 20%
		{"right at the threshold is a failure", 4, 3, model.TaskFailed, true},                  // 1/4 = 25%
		{"well past the threshold is a failure", 3, 0, model.TaskFailed, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			status, msg := completionStatus(c.total, c.processed)
			if status != c.wantStatus {
				t.Errorf("completionStatus(%d, %d) = (%q, %q), want status %q", c.total, c.processed, status, msg, c.wantStatus)
			}
			if c.wantMessage && msg == "" {
				t.Error("expected a non-empty message describing the failures")
			}
			if !c.wantMessage && msg != "" {
				t.Errorf("expected no message, got %q", msg)
			}
		})
	}
}

func TestRunReportsWarningOnPartialFailure(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Collision Series")
	os.MkdirAll(seriesDir, 0o755)
	// Two different filenames that both parse to chapter 3 - one succeeds,
	// the other refuses to overwrite it. 1 failure out of 6 files (~17%)
	// should land under the warning threshold, not failed.
	createZip(t, filepath.Join(seriesDir, "capitulo-1.cbz"))
	createZip(t, filepath.Join(seriesDir, "capitulo-2.cbz"))
	createZip(t, filepath.Join(seriesDir, "capitulo-3.cbz"))
	createZip(t, filepath.Join(seriesDir, "chapter-3.cbz"))
	createZip(t, filepath.Join(seriesDir, "capitulo-4.cbz"))
	createZip(t, filepath.Join(seriesDir, "capitulo-5.cbz"))

	m, _ := newTestManager(t)
	m.Start()
	defer m.Stop()

	task, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	final := waitForStatus(t, m, task.ID, model.TaskCompletedWithWarnings, 5*time.Second)
	if final.TotalFiles != 6 {
		t.Errorf("TotalFiles = %d, want 6", final.TotalFiles)
	}
	if final.ProcessedFiles != 5 {
		t.Errorf("ProcessedFiles = %d, want 5 (one of the two chapter-3 files must fail to move)", final.ProcessedFiles)
	}
	if final.Error == "" {
		t.Error("expected a non-empty summary message describing the partial failure")
	}
}

func TestDeleteRejectsUnfinishedTask(t *testing.T) {
	m, _ := newTestManager(t)
	task, err := m.Enqueue("/does/not/matter")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(task.ID); err == nil {
		t.Error("expected Delete to reject a still-pending task")
	}
}

func TestDeleteRemovesFinishedTask(t *testing.T) {
	m, st := newTestManager(t)
	task, err := m.Enqueue("/does/not/matter")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(task.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	got, err := st.GetTask(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != nil {
		t.Error("expected the task to be gone after Delete")
	}
}

func TestDeleteFinishedOnlyRemovesFinishedTasks(t *testing.T) {
	m, _ := newTestManager(t)
	pending, err := m.Enqueue("/does/not/matter/1")
	if err != nil {
		t.Fatal(err)
	}
	toCancel, err := m.Enqueue("/does/not/matter/2")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Cancel(toCancel.ID); err != nil {
		t.Fatal(err)
	}

	n, err := m.DeleteFinished()
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("DeleteFinished deleted %d tasks, want 1", n)
	}
	if got, _ := m.Get(pending.ID); got == nil {
		t.Error("expected the still-pending task to survive DeleteFinished")
	}
	if got, _ := m.Get(toCancel.ID); got != nil {
		t.Error("expected the cancelled task to be removed by DeleteFinished")
	}
}

func TestCancelPendingTaskIsImmediate(t *testing.T) {
	m, _ := newTestManager(t)
	// Not calling Start(): task manager has no running workers, so a
	// pending task should stay pending until we cancel it directly.
	task, err := m.Enqueue("/does/not/matter")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Cancel(task.ID); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(task.ID)
	if got.Status != model.TaskCancelled {
		t.Errorf("status = %q, want cancelled", got.Status)
	}
}

func TestCancelRunningTaskStopsBetweenFiles(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Slow Series")
	os.MkdirAll(seriesDir, 0o755)
	for i := 1; i <= 5; i++ {
		createZip(t, filepath.Join(seriesDir, "c00"+string(rune('0'+i))+".cbz"))
	}

	m, _ := newTestManager(t)
	// Force cancellation to fire almost immediately by pre-flagging it
	// before Start() even claims the task, simulating a user hitting
	// "cancel" a moment after starting a job.
	task, err := m.Enqueue(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	go func() {
		time.Sleep(5 * time.Millisecond)
		m.Cancel(task.ID)
	}()

	m.Start()
	defer m.Stop()

	final := waitForStatusAny(t, m, task.ID, []model.TaskStatus{model.TaskCancelled, model.TaskCompleted}, 5*time.Second)

	// Whichever way the race with the sleep goes, the important invariant
	// is: every archive Mangarium touched is a well-formed, fully renamed
	// zip - never a partially-written one.
	entries, err := os.ReadDir(seriesDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if filepath.Ext(e.Name()) != ".cbz" {
			continue
		}
		r, err := zip.OpenReader(filepath.Join(seriesDir, e.Name()))
		if err != nil {
			t.Errorf("archive %q is not a valid zip after cancellation: %v", e.Name(), err)
			continue
		}
		r.Close()
	}
	t.Logf("task finished as %q with %d/%d files processed", final.Status, final.ProcessedFiles, final.TotalFiles)
}

func waitForStatusAny(t *testing.T, m *Manager, taskID string, want []model.TaskStatus, timeout time.Duration) *model.Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := m.Get(taskID)
		if err != nil {
			t.Fatal(err)
		}
		if task != nil {
			for _, w := range want {
				if task.Status == w {
					return task
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	task, _ := m.Get(taskID)
	t.Fatalf("task %s did not reach any of %v within %s, last seen: %+v", taskID, want, timeout, task)
	return nil
}

func TestRecoveryResetsRunningTasksToPending(t *testing.T) {
	_, st := newTestManager(t)
	now := time.Now().UTC()
	st.SaveTask(model.Task{ID: "abandoned", FolderPath: "/x", Status: model.TaskRunning, CreatedAt: now, StartedAt: &now})

	m2 := NewManager(st, providers.NewRegistry(nil), 1)
	m2.Start()
	defer m2.Stop()

	// Give the recovery + worker loop a moment; the folder doesn't exist so
	// it'll quickly fail, but the important thing is it left "running" and
	// got picked back up rather than sitting stuck forever.
	waitForStatus(t, m2, "abandoned", model.TaskFailed, 5*time.Second)
}
