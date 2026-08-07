package store

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/Coolknight/Mangarium/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestSaveAndGetTask(t *testing.T) {
	s := openTestStore(t)
	task := model.Task{ID: "t1", FolderPath: "/lib/Naruto", Status: model.TaskPending, CreatedAt: time.Now().UTC()}
	if err := s.SaveTask(task); err != nil {
		t.Fatalf("SaveTask: %v", err)
	}

	got, err := s.GetTask("t1")
	if err != nil || got == nil {
		t.Fatalf("GetTask: %v, %+v", err, got)
	}
	if got.FolderPath != "/lib/Naruto" || got.Status != model.TaskPending {
		t.Errorf("got %+v", got)
	}

	if got, err := s.GetTask("missing"); err != nil || got != nil {
		t.Errorf("GetTask(missing) = %+v, %v, want nil, nil", got, err)
	}
}

func TestClaimNextPendingTask(t *testing.T) {
	s := openTestStore(t)
	base := time.Now().UTC()
	s.SaveTask(model.Task{ID: "t1", FolderPath: "/a", Status: model.TaskPending, CreatedAt: base})
	s.SaveTask(model.Task{ID: "t2", FolderPath: "/b", Status: model.TaskPending, CreatedAt: base.Add(time.Second)})

	claimed, err := s.ClaimNextPendingTask()
	if err != nil || claimed == nil {
		t.Fatalf("ClaimNextPendingTask: %v, %+v", err, claimed)
	}
	if claimed.ID != "t1" {
		t.Errorf("claimed %q, want t1 (oldest)", claimed.ID)
	}
	if claimed.Status != model.TaskRunning {
		t.Errorf("claimed task status = %q, want running", claimed.Status)
	}
	if claimed.StartedAt == nil {
		t.Error("claimed task should have StartedAt set")
	}

	claimed2, err := s.ClaimNextPendingTask()
	if err != nil || claimed2 == nil || claimed2.ID != "t2" {
		t.Fatalf("second claim = %v, %+v, want t2", err, claimed2)
	}

	claimed3, err := s.ClaimNextPendingTask()
	if err != nil || claimed3 != nil {
		t.Errorf("third claim = %v, %+v, want nil (nothing pending)", err, claimed3)
	}
}

func TestResetRunningTasksToPending(t *testing.T) {
	s := openTestStore(t)
	now := time.Now().UTC()
	s.SaveTask(model.Task{ID: "t1", Status: model.TaskRunning, CreatedAt: now, StartedAt: &now})
	s.SaveTask(model.Task{ID: "t2", Status: model.TaskCompleted, CreatedAt: now})

	if err := s.ResetRunningTasksToPending(); err != nil {
		t.Fatal(err)
	}
	t1, _ := s.GetTask("t1")
	if t1.Status != model.TaskPending {
		t.Errorf("t1 status = %q, want pending", t1.Status)
	}
	t2, _ := s.GetTask("t2")
	if t2.Status != model.TaskCompleted {
		t.Errorf("t2 status = %q, want unchanged completed", t2.Status)
	}
}

func TestLogs(t *testing.T) {
	s := openTestStore(t)
	s.SaveTask(model.Task{ID: "t1", Status: model.TaskRunning, CreatedAt: time.Now().UTC()})

	for i := 0; i < 3; i++ {
		if err := s.AppendLog(model.TaskLogEntry{TaskID: "t1", Timestamp: time.Now().UTC(), Kind: "file", Message: "did a thing"}); err != nil {
			t.Fatal(err)
		}
	}
	logs, err := s.GetLogs("t1")
	if err != nil {
		t.Fatal(err)
	}
	if len(logs) != 3 {
		t.Errorf("got %d logs, want 3", len(logs))
	}
}

func TestSeriesCache(t *testing.T) {
	s := openTestStore(t)
	ref := model.SeriesRef{Provider: model.ProviderAniList, ID: "223"}

	if md, err := s.GetCachedSeries(ref, time.Hour); err != nil || md != nil {
		t.Fatalf("expected cache miss, got %v, %v", md, err)
	}

	if err := s.CacheSeries(model.SeriesMetadata{Ref: ref, Title: "Dragon Ball"}); err != nil {
		t.Fatal(err)
	}
	md, err := s.GetCachedSeries(ref, time.Hour)
	if err != nil || md == nil || md.Title != "Dragon Ball" {
		t.Fatalf("expected cache hit, got %+v, %v", md, err)
	}

	if md, err := s.GetCachedSeries(ref, 0); err != nil || md != nil {
		t.Errorf("expected stale cache (maxAge=0) to miss, got %+v, %v", md, err)
	}
}

func TestConfig(t *testing.T) {
	s := openTestStore(t)
	if _, ok, err := s.GetConfig("libraryRoot"); err != nil || ok {
		t.Fatalf("expected unset config, got ok=%v err=%v", ok, err)
	}
	if err := s.SetConfig("libraryRoot", "/mnt/manga"); err != nil {
		t.Fatal(err)
	}
	v, ok, err := s.GetConfig("libraryRoot")
	if err != nil || !ok || v != "/mnt/manga" {
		t.Fatalf("got %q, %v, %v", v, ok, err)
	}
	if err := s.SetConfig("libraryRoot", "/mnt/manga2"); err != nil {
		t.Fatal(err)
	}
	v, _, _ = s.GetConfig("libraryRoot")
	if v != "/mnt/manga2" {
		t.Errorf("SetConfig should overwrite, got %q", v)
	}
}
