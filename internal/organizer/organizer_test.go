package organizer

import (
	"archive/zip"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/Coolknight/Mangarium/internal/comicinfo"
	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/scanner"
)

func TestFormatNumber(t *testing.T) {
	cases := []struct {
		n     float64
		width int
		want  string
	}{
		{1, 3, "001"},
		{32, 3, "032"},
		{32.2, 3, "032.2"},
		{5, 2, "05"},
		{1032, 3, "1032"},
	}
	for _, c := range cases {
		if got := formatNumber(c.n, c.width); got != c.want {
			t.Errorf("formatNumber(%v, %d) = %q, want %q", c.n, c.width, got, c.want)
		}
	}
}

func TestComputeWidths(t *testing.T) {
	f := func(n float64) *float64 { return &n }
	files := []model.ParsedFile{
		{Kind: model.FileKindChapterArchive, ChapterNum: f(5)},
		{Kind: model.FileKindChapterArchive, ChapterNum: f(42), VolumeNum: f(4)},
	}
	chW, volW := computeWidths(files, nil)
	if chW != 3 { // minimum width even though max observed is 42 (2 digits)
		t.Errorf("chapterWidth = %d, want 3 (minimum)", chW)
	}
	if volW != 2 {
		t.Errorf("volumeWidth = %d, want 2 (minimum)", volW)
	}

	chW, volW = computeWidths(files, &model.SeriesMetadata{TotalChapters: 1032, TotalVolumes: 103})
	if chW != 4 {
		t.Errorf("chapterWidth with provider total 1032 = %d, want 4", chW)
	}
	if volW != 3 {
		t.Errorf("volumeWidth with provider total 103 = %d, want 3", volW)
	}
}

func createZip(t *testing.T, path string, files map[string]string) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(content))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
}

func TestOrganizeGroupsByProviderChapterVolumeMapping(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Wistoria")
	os.MkdirAll(seriesDir, 0o755)

	// No volume marker anywhere - not in the filename, not in a
	// containing folder - so the only signal available is provider data.
	createZip(t, filepath.Join(seriesDir, "capitulo-57.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "capitulo-58.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "capitulo-33.cbz"), map[string]string{"1.jpg": "a"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	md := &model.SeriesMetadata{
		ChapterVolumes: map[string]string{
			"57": "15",
			"58": "15",
			// 33 deliberately omitted, mirroring a real MangaDex "No
			// Volume" bucket entry - it should stay ungrouped, not error.
		},
	}

	finalPath, err := Organize(context.Background(), sf, md, Options{}, nil, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	vol15 := filepath.Join(finalPath, "Volume 15")
	for _, name := range []string{"Chapter 057.cbz", "Chapter 058.cbz"} {
		if _, err := os.Stat(filepath.Join(vol15, name)); err != nil {
			t.Errorf("expected %q inside Volume 15 (from provider data): %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(finalPath, "Chapter 033.cbz")); err != nil {
		t.Errorf("expected ungrouped Chapter 033.cbz at series root: %v", err)
	}
}

func TestOrganizeInterpolatesVolumeAcrossProviderDataGap(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Latna Saga")
	os.MkdirAll(seriesDir, 0o755)

	// Reproduces a real MangaDex series where chapters 9-45 have no
	// chapter record at all (not even an "unavailable" one) - only 0-8 and
	// 46-50 are known, both mapped to volume 1. Chapters in the gap should
	// still land in Volume 01 by interpolation.
	for _, ch := range []string{"5", "9", "20", "45", "46"} {
		createZip(t, filepath.Join(seriesDir, "chapter-"+ch+".cbz"), map[string]string{"1.jpg": "a"})
	}

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	md := &model.SeriesMetadata{
		ChapterVolumes: map[string]string{
			"0": "1", "1": "1", "2": "1", "3": "1", "4": "1", "5": "1", "6": "1", "7": "1", "8": "1",
			"46": "1", "47": "1", "48": "1", "49": "1", "50": "1",
			"51": "2",
		},
	}

	finalPath, err := Organize(context.Background(), sf, md, Options{}, nil, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	vol1 := filepath.Join(finalPath, "Volume 01")
	for _, name := range []string{"Chapter 005.cbz", "Chapter 009.cbz", "Chapter 020.cbz", "Chapter 045.cbz", "Chapter 046.cbz"} {
		if _, err := os.Stat(filepath.Join(vol1, name)); err != nil {
			t.Errorf("expected %q inside Volume 01 (interpolated across the data gap): %v", name, err)
		}
	}
}

func TestOrganizeDoesNotInterpolateAcrossAVolumeBoundary(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Wistoria")
	os.MkdirAll(seriesDir, 0o755)

	// Chapter 50.5 sits between a known volume-1 chapter (50) and a known
	// volume-2 chapter (51) - a real boundary, not a data gap - so it must
	// stay ungrouped rather than get guessed into either volume.
	createZip(t, filepath.Join(seriesDir, "chapter-50.5.cbz"), map[string]string{"1.jpg": "a"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	md := &model.SeriesMetadata{ChapterVolumes: map[string]string{"50": "1", "51": "2"}}

	finalPath, err := Organize(context.Background(), sf, md, Options{}, nil, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	if _, err := os.Stat(filepath.Join(finalPath, "Chapter 050.5.cbz")); err != nil {
		t.Errorf("expected ungrouped Chapter 050.5.cbz at series root, not assigned to either volume: %v", err)
	}
}

func TestOrganizeFilenameVolumeWinsOverProviderMapping(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Wistoria")
	os.MkdirAll(seriesDir, 0o755)

	// This file's own name says volume 2 - that must win even though the
	// (deliberately wrong/conflicting, as if stale) provider data says 15.
	createZip(t, filepath.Join(seriesDir, "capitulo-57 (v02).cbz"), map[string]string{"1.jpg": "a"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	md := &model.SeriesMetadata{ChapterVolumes: map[string]string{"57": "15"}}

	finalPath, err := Organize(context.Background(), sf, md, Options{}, nil, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	if _, err := os.Stat(filepath.Join(finalPath, "Volume 02", "Chapter 057.cbz")); err != nil {
		t.Errorf("expected the filename's own volume (02) to win over provider data (15): %v", err)
	}
	if _, err := os.Stat(filepath.Join(finalPath, "Volume 15")); err == nil {
		t.Error("Volume 15 should not have been created - the filename's own volume marker should have taken priority")
	}
}

func TestOrganizeEndToEnd(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Dragon Ball {AniList-223}")
	if err := os.MkdirAll(seriesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	createZip(t, filepath.Join(seriesDir, "Dragon Ball - c001 (v01).cbz"), map[string]string{"001.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "Dragon Ball - c002 (v01).cbz"), map[string]string{"001.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "Dragon Ball c045.cbz"), map[string]string{"001.jpg": "a"})
	os.WriteFile(filepath.Join(seriesDir, "Thumbs.db"), []byte("junk"), 0o644)

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatalf("ScanSeriesFolder: %v", err)
	}

	md := &model.SeriesMetadata{
		Ref:           *sf.Ref,
		Title:         "Dragon Ball",
		TotalChapters: 519,
		TotalVolumes:  42,
		Writer:        "Akira Toriyama",
	}

	var events []ProgressEvent
	finalPath, err := Organize(context.Background(), sf, md, Options{DropTrashInsideArchives: true}, func(e ProgressEvent) {
		events = append(events, e)
	}, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	// Series folder shouldn't be renamed since Options.RenameSeriesFolder was left false.
	if finalPath != seriesDir {
		t.Errorf("finalPath = %q, want unchanged %q", finalPath, seriesDir)
	}

	if _, err := os.Stat(filepath.Join(seriesDir, "Thumbs.db")); !os.IsNotExist(err) {
		t.Error("Thumbs.db should have been deleted")
	}

	vol01 := filepath.Join(seriesDir, "Volume 01")
	if entries, err := os.ReadDir(vol01); err != nil {
		t.Fatalf("Volume 01 folder missing: %v", err)
	} else if len(entries) != 2 {
		t.Errorf("Volume 01 has %d entries, want 2", len(entries))
	}
	for _, name := range []string{"Chapter 001.cbz", "Chapter 002.cbz"} {
		if _, err := os.Stat(filepath.Join(vol01, name)); err != nil {
			t.Errorf("expected %q in Volume 01: %v", name, err)
		}
	}
	// Chapter 045 has no volume tag, so it should stay at the series root.
	if _, err := os.Stat(filepath.Join(seriesDir, "Chapter 045.cbz")); err != nil {
		t.Errorf("expected Chapter 045.cbz at series root: %v", err)
	}

	ci, err := comicinfo.ReadFromZip(filepath.Join(vol01, "Chapter 001.cbz"))
	if err != nil || ci == nil {
		t.Fatalf("ReadFromZip: %v, %+v", err, ci)
	}
	if ci.Series != "Dragon Ball" || ci.Writer != "Akira Toriyama" || ci.Volume != 1 || ci.Number != "1" {
		t.Errorf("ComicInfo = %+v, want Series/Writer/Volume/Number populated", ci)
	}
}

func TestOrganizeRenamesFolderBeforeMovingFiles(t *testing.T) {
	root := t.TempDir()
	// Folder name deliberately differs from (and has different tag casing
	// than) the official title, so RenameSeriesFolder actually triggers a
	// rename before any chapter gets touched - this exact ordering is what
	// triggered the original bug: chapters were moved using their stale
	// pre-rename absolute path, which no longer existed once the parent
	// directory itself had already been renamed out from under them.
	seriesDir := filepath.Join(root, "Wistoria {anilist-125116}")
	if err := os.MkdirAll(seriesDir, 0o755); err != nil {
		t.Fatal(err)
	}

	createZip(t, filepath.Join(seriesDir, "capitulo-1.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "capitulo-2.cbz"), map[string]string{"1.jpg": "a"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatalf("ScanSeriesFolder: %v", err)
	}

	md := &model.SeriesMetadata{Ref: *sf.Ref, Title: "Wistoria: Wand and Sword"}

	var events []ProgressEvent
	finalPath, err := Organize(context.Background(), sf, md, DefaultOptions(), func(e ProgressEvent) {
		events = append(events, e)
	}, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	wantPath := filepath.Join(root, "Wistoria - Wand and Sword {AniList-125116}")
	if finalPath != wantPath {
		t.Fatalf("finalPath = %q, want %q", finalPath, wantPath)
	}

	for _, name := range []string{"Chapter 001.cbz", "Chapter 002.cbz"} {
		if _, err := os.Stat(filepath.Join(wantPath, name)); err != nil {
			t.Errorf("expected %q in the renamed folder: %v", name, err)
		}
	}

	for _, e := range events {
		if e.Kind == EventError || e.Kind == EventWarning {
			t.Errorf("unexpected %s event (chapters should move cleanly after the rename): %s", e.Kind, e.Message)
		}
	}
}

func TestOrganizeRemovesStalePoster(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Dragon Ball {AniList-223}")
	if err := os.MkdirAll(seriesDir, 0o755); err != nil {
		t.Fatal(err)
	}
	createZip(t, filepath.Join(seriesDir, "capitulo-1.cbz"), map[string]string{"1.jpg": "a"})
	if err := os.WriteFile(filepath.Join(seriesDir, "poster.jpg"), []byte("old poster"), 0o644); err != nil {
		t.Fatal(err)
	}

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatalf("ScanSeriesFolder: %v", err)
	}

	// CoverImageURL is set to prove Organize no longer downloads a poster
	// even when metadata would previously have triggered one - reader apps
	// like Kavita can misidentify a loose poster image as its own series.
	md := &model.SeriesMetadata{Ref: *sf.Ref, Title: "Dragon Ball", CoverImageURL: "https://example.com/cover.jpg"}

	finalPath, err := Organize(context.Background(), sf, md, DefaultOptions(), nil, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}

	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif"} {
		if _, err := os.Stat(filepath.Join(finalPath, "poster"+ext)); !os.IsNotExist(err) {
			t.Errorf("expected no poster%s after Organize, stat err = %v", ext, err)
		}
	}
}

func TestMoveFileRefusesToOverwriteADifferentFile(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src.cbz")
	dst := filepath.Join(dir, "dst.cbz")
	os.WriteFile(src, []byte("source content"), 0o644)
	os.WriteFile(dst, []byte("pre-existing content"), 0o644)

	err := moveFile(src, dst)
	if err == nil {
		t.Fatal("moveFile silently overwrote an existing different file - this is exactly the data-loss bug being guarded against")
	}

	// Neither file should have been touched.
	srcData, _ := os.ReadFile(src)
	dstData, _ := os.ReadFile(dst)
	if string(srcData) != "source content" {
		t.Errorf("src content changed: %q", srcData)
	}
	if string(dstData) != "pre-existing content" {
		t.Errorf("dst content changed: %q", dstData)
	}
}

func TestOrganizeSurfacesCollisionInsteadOfLosingAFile(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Collision Test")
	os.MkdirAll(seriesDir, 0o755)

	// Two distinctly-named source files that (whatever the reason - a
	// duplicate, or a misread number) both parse to chapter 1: this must
	// never silently destroy one of them.
	createZip(t, filepath.Join(seriesDir, "capitulo-1.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "ch01.cbz"), map[string]string{"1.jpg": "b"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	var errored bool
	_, err = Organize(context.Background(), sf, nil, Options{}, func(e ProgressEvent) {
		if e.Kind == EventError {
			errored = true
		}
	}, nil)
	if err != nil {
		t.Fatalf("Organize: %v", err)
	}
	if !errored {
		t.Error("expected a collision error event, got none")
	}

	// Exactly one of the two originals should have been renamed to
	// "Chapter 001.cbz"; the OTHER original file must still exist
	// untouched under its own name rather than having been destroyed.
	_, chapterErr := os.Stat(filepath.Join(seriesDir, "Chapter 001.cbz"))
	_, capituloErr := os.Stat(filepath.Join(seriesDir, "capitulo-1.cbz"))
	_, chErr := os.Stat(filepath.Join(seriesDir, "ch01.cbz"))

	if chapterErr != nil {
		t.Errorf("expected the first-processed file to have become Chapter 001.cbz: %v", chapterErr)
	}
	if capituloErr != nil && chErr != nil {
		t.Error("both original files are gone - one got silently destroyed instead of the move being refused")
	}
}

func TestOrganizeRespectsShouldStopBetweenFiles(t *testing.T) {
	root := t.TempDir()
	seriesDir := filepath.Join(root, "Naruto {AniList-30013}")
	os.MkdirAll(seriesDir, 0o755)
	createZip(t, filepath.Join(seriesDir, "c001.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "c002.cbz"), map[string]string{"1.jpg": "a"})
	createZip(t, filepath.Join(seriesDir, "c003.cbz"), map[string]string{"1.jpg": "a"})

	sf, err := scanner.ScanSeriesFolder(seriesDir)
	if err != nil {
		t.Fatal(err)
	}

	processed := 0
	stopAfter := 1
	_, err = Organize(context.Background(), sf, nil, Options{}, func(e ProgressEvent) {
		if e.Kind == EventFile {
			processed++
		}
	}, func() bool { return processed >= stopAfter })

	if err != ErrStopped {
		t.Fatalf("Organize err = %v, want ErrStopped", err)
	}
	if processed != stopAfter {
		t.Errorf("processed %d files, want exactly %d (stop should apply between files only)", processed, stopAfter)
	}
}

func TestSanitizeFileName(t *testing.T) {
	got := sanitizeFileName(`Bad: Name / With * Chars?`)
	for _, bad := range []string{"/", "*", "?", ":"} {
		if got != "" && containsRune(got, bad) && bad != " -" {
			// ':' becomes ' -', so just check the truly forbidden ones.
			if bad == "/" || bad == "*" || bad == "?" {
				t.Errorf("sanitizeFileName result %q still contains forbidden char %q", got, bad)
			}
		}
	}
}

func containsRune(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
