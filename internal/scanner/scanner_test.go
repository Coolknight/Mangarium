package scanner

import (
	"os"
	"path/filepath"
	"testing"
)

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestListDirIncludesFilesAndFoldersFirst(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Zeta Series"), 0o755)
	os.MkdirAll(filepath.Join(root, "Alpha Series {AniList-1}"), 0o755)
	touch(t, filepath.Join(root, "notes.txt"))
	touch(t, filepath.Join(root, "download.sh"))

	entries, err := ListDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 4 {
		t.Fatalf("got %d entries, want 4 (2 dirs + 2 files), got: %+v", len(entries), entries)
	}

	// Directories first (alphabetical), then files (alphabetical).
	wantOrder := []struct {
		name  string
		isDir bool
	}{
		{"Alpha Series {AniList-1}", true},
		{"Zeta Series", true},
		{"download.sh", false},
		{"notes.txt", false},
	}
	for i, want := range wantOrder {
		if entries[i].Name != want.name || entries[i].IsDir != want.isDir {
			t.Errorf("entries[%d] = %+v, want name=%q isDir=%v", i, entries[i], want.name, want.isDir)
		}
	}

	for _, e := range entries {
		if !e.IsDir && (e.Ref != nil || e.IsTagged) {
			t.Errorf("file entry %q should not have tag data: %+v", e.Name, e)
		}
	}
	// The tagged directory should still carry its ref.
	for _, e := range entries {
		if e.Name == "Alpha Series {AniList-1}" && (e.Ref == nil || !e.IsTagged) {
			t.Errorf("tagged directory entry missing ref: %+v", e)
		}
	}
}

func TestScanSeriesFolderInfersVolumeFromFolderName(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "One Piece {AniList-30013}")

	// Chapter with no volume marker in its own filename, grouped purely by
	// its containing folder's name - several naming variants at once.
	touch(t, filepath.Join(seriesDir, "Volume 01", "Chapter 001.cbz"))
	touch(t, filepath.Join(seriesDir, "Vol.2", "Chapter 005.cbz"))
	touch(t, filepath.Join(seriesDir, "V3", "Chapter 010.cbz"))
	// A chapter that already carries its own volume marker; the folder
	// name should be irrelevant here since the filename already won.
	touch(t, filepath.Join(seriesDir, "Extras", "Chapter 020 (v9).cbz"))
	// Directly in the series root: must NOT pick up the series folder's
	// own name (which contains a provider tag, not a volume marker) as a
	// volume number.
	touch(t, filepath.Join(seriesDir, "Chapter 099.cbz"))
	// A folder that looks nothing like a volume marker: no inference.
	touch(t, filepath.Join(seriesDir, "Bonus Content", "Chapter 200.cbz"))

	sf, err := ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatalf("ScanSeriesFolder: %v", err)
	}

	got := map[string]*float64{}
	for _, f := range sf.Files {
		got[filepath.Base(f.Path)] = f.VolumeNum
	}

	want := map[string]float64{
		"Chapter 001.cbz":      1,
		"Chapter 005.cbz":      2,
		"Chapter 010.cbz":      3,
		"Chapter 020 (v9).cbz": 9,
	}
	for name, wantVol := range want {
		v, ok := got[name]
		if !ok || v == nil {
			t.Errorf("%s: VolumeNum = nil, want %v", name, wantVol)
			continue
		}
		if *v != wantVol {
			t.Errorf("%s: VolumeNum = %v, want %v", name, *v, wantVol)
		}
	}

	for _, name := range []string{"Chapter 099.cbz", "Chapter 200.cbz"} {
		if v, ok := got[name]; ok && v != nil {
			t.Errorf("%s: VolumeNum = %v, want nil (no volume signal available)", name, *v)
		}
	}
}
