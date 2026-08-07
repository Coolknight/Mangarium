package comicinfo

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func makeTestArchive(t *testing.T, dir string, entries map[string]string) string {
	t.Helper()
	path := filepath.Join(dir, "test.cbz")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestWriteReadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := makeTestArchive(t, dir, map[string]string{
		"001.jpg":   "fake image bytes",
		"002.jpg":   "fake image bytes",
		"Thumbs.db": "junk",
	})

	info := &ComicInfo{Series: "Dragon Ball", Number: "1", Volume: 1, Writer: "Akira Toriyama"}
	if err := WriteToZip(path, info, true); err != nil {
		t.Fatalf("WriteToZip: %v", err)
	}

	got, err := ReadFromZip(path)
	if err != nil {
		t.Fatalf("ReadFromZip: %v", err)
	}
	if got == nil {
		t.Fatal("ReadFromZip returned nil, want populated ComicInfo")
	}
	if got.Series != "Dragon Ball" || got.Number != "1" || got.Volume != 1 || got.Writer != "Akira Toriyama" {
		t.Errorf("round-tripped ComicInfo = %+v, want Series/Number/Volume/Writer set", got)
	}

	r, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	names := map[string]bool{}
	for _, f := range r.File {
		names[f.Name] = true
	}
	if names["Thumbs.db"] {
		t.Error("Thumbs.db should have been dropped by WriteToZip(dropTrash=true)")
	}
	if !names["001.jpg"] || !names["002.jpg"] {
		t.Error("original image entries should survive the rewrite")
	}
	if !names[fileName] {
		t.Error("ComicInfo.xml should be present after WriteToZip")
	}
}

func TestCountPages(t *testing.T) {
	dir := t.TempDir()
	path := makeTestArchive(t, dir, map[string]string{
		"001.jpg":       "a",
		"002.png":       "b",
		"ComicInfo.xml": "<ComicInfo></ComicInfo>",
		"Thumbs.db":     "junk",
	})
	n, err := CountPages(path)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("CountPages = %d, want 2", n)
	}
}

func TestMergePrefersIncoming(t *testing.T) {
	existing := &ComicInfo{Series: "Old Title", Writer: "Unknown", PageCount: 20, Notes: "kept from old file"}
	incoming := &ComicInfo{Series: "Dragon Ball", Writer: "Akira Toriyama"}

	merged := Merge(existing, incoming)
	if merged.Series != "Dragon Ball" {
		t.Errorf("Series = %q, want provider value to win", merged.Series)
	}
	if merged.Writer != "Akira Toriyama" {
		t.Errorf("Writer = %q, want provider value to win", merged.Writer)
	}
	if merged.PageCount != 20 {
		t.Errorf("PageCount = %d, want existing value preserved (incoming didn't set it)", merged.PageCount)
	}
	if merged.Notes != "kept from old file" {
		t.Errorf("Notes = %q, want existing value preserved", merged.Notes)
	}
}

func TestMergeHandlesNils(t *testing.T) {
	if m := Merge(nil, nil); m == nil {
		t.Fatal("Merge(nil, nil) must not return nil")
	}
	if m := Merge(nil, &ComicInfo{Series: "X"}); m.Series != "X" {
		t.Errorf("Merge(nil, incoming) = %+v, want Series X", m)
	}
	if m := Merge(&ComicInfo{Series: "X"}, nil); m.Series != "X" {
		t.Errorf("Merge(existing, nil) = %+v, want Series X preserved", m)
	}
}
