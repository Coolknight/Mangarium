package store

import (
	"encoding/json"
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

// TestSeriesCacheIgnoresPreSchemaVersionEntry reproduces the real bug: a
// series organized once before ChapterVolumes (or any future field
// organize.go comes to depend on) existed left behind a cache row with no
// schema_version stamped (or an old one). Every run since would silently
// keep reusing that pre-feature snapshot - metadata resolution looking
// completely successful while a field it never had stayed permanently
// empty. A row from an older schema version must be treated as a miss.
func TestSeriesCacheIgnoresPreSchemaVersionEntry(t *testing.T) {
	s := openTestStore(t)
	ref := model.SeriesRef{Provider: model.ProviderMangaDex, ID: "e43a7f5b-6ae7-478d-a4d5-53c8dc3ce52f"}

	data, err := json.Marshal(model.SeriesMetadata{Ref: ref, Title: "Tsue to Tsurugi no Wistoria"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a row written by a version of Mangarium before
	// schema_version existed (defaults to 0) or by an older feature
	// version, bypassing CacheSeries entirely - exactly what's sitting in
	// a real user's database from before this column was introduced.
	if _, err := s.db.Exec(
		`INSERT INTO series_cache (provider, ref_id, metadata, fetched_at, schema_version) VALUES (?, ?, ?, ?, 0)`,
		string(ref.Provider), ref.ID, string(data), time.Now().UTC().Format(timeFormat),
	); err != nil {
		t.Fatal(err)
	}

	md, err := s.GetCachedSeries(ref, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if md != nil {
		t.Fatalf("expected a pre-schema-version row to be treated as a cache miss, got a hit: %+v", md)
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
