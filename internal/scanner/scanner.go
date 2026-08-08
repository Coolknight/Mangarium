// Package scanner finds manga/comic series folders on disk. It never
// mutates the filesystem — that's organizer's job — it only reads directory
// structure and hands parsed file lists to the rest of the pipeline.
package scanner

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/parser"
)

// DirEntry is a lightweight directory listing row used by the frontend's
// folder browser to let a user navigate the filesystem and pick a library
// root or specific series folders. Files are included alongside
// directories (with IsDir false and no Ref/IsTagged, since tagging only
// applies to a series folder) purely so the browser shows what's actually
// there instead of silently hiding loose files.
//
// IsOrganized is left false by ListDir itself - it has no store access -
// and is filled in by the API handler, which is the layer that already
// talks to the task manager.
type DirEntry struct {
	Name        string           `json:"name"`
	Path        string           `json:"path"`
	IsDir       bool             `json:"isDir"`
	Ref         *model.SeriesRef `json:"ref,omitempty"`
	IsTagged    bool             `json:"isTagged"`
	IsOrganized bool             `json:"isOrganized"`
}

// ListDir lists the immediate contents of path - directories first, then
// files, each group sorted by name - so a folder full of thousands of
// series still shows them up top. It is cheap (a single readdir, no
// recursion) so it stays fast even at that scale.
func ListDir(path string) ([]DirEntry, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, fmt.Errorf("scanner: read dir %q: %w", path, err)
	}

	out := make([]DirEntry, 0, len(entries))
	for _, e := range entries {
		if e.IsDir() {
			ref, _ := parser.ParseFolderTag(e.Name())
			out = append(out, DirEntry{
				Name:     e.Name(),
				Path:     filepath.Join(path, e.Name()),
				IsDir:    true,
				Ref:      ref,
				IsTagged: ref != nil,
			})
			continue
		}
		out = append(out, DirEntry{
			Name:  e.Name(),
			Path:  filepath.Join(path, e.Name()),
			IsDir: false,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].IsDir != out[j].IsDir {
			return out[i].IsDir
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// ListSeriesFolders is a convenience wrapper over ListDir that returns
// model.SeriesFolder shells (name/ref/clean title only, no Files) for every
// immediate subdirectory of root. Used by the frontend's library view to
// show thousands of series without walking every file up front.
func ListSeriesFolders(root string) ([]model.SeriesFolder, error) {
	entries, err := ListDir(root)
	if err != nil {
		return nil, err
	}
	out := make([]model.SeriesFolder, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir {
			continue
		}
		_, clean := parser.ParseFolderTag(e.Name)
		out = append(out, model.SeriesFolder{
			Path:       e.Path,
			Name:       e.Name,
			Ref:        e.Ref,
			CleanTitle: clean,
		})
	}
	return out, nil
}

// ComputeFolderSignature walks root recursively and summarizes every
// regular file found under it - count, total size, newest modification
// time. It never reads a file's content, only os.Stat/os.ReadDir
// metadata, so it costs about the same as ScanSeriesFolder's walk despite
// covering every file in the tree.
func ComputeFolderSignature(root string) (model.FolderSignature, error) {
	var sig model.FolderSignature
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sig.FileCount++
		sig.TotalSize += info.Size()
		if info.ModTime().After(sig.MaxModTime) {
			sig.MaxModTime = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return model.FolderSignature{}, fmt.Errorf("scanner: compute folder signature %q: %w", root, err)
	}
	return sig, nil
}

// ScanSeriesFolder walks a single series folder recursively and parses
// every file it finds. It descends into subdirectories (so pre-existing
// "Volume 01" folders are handled) but treats "__MACOSX" and any directory
// parser.IsTrash flags as junk to be reported, not descended into.
func ScanSeriesFolder(path string) (model.SeriesFolder, error) {
	info, err := os.Stat(path)
	if err != nil {
		return model.SeriesFolder{}, fmt.Errorf("scanner: stat %q: %w", path, err)
	}
	if !info.IsDir() {
		return model.SeriesFolder{}, fmt.Errorf("scanner: %q is not a directory", path)
	}

	name := filepath.Base(path)
	ref, clean := parser.ParseFolderTag(name)

	sf := model.SeriesFolder{Path: path, Name: name, Ref: ref, CleanTitle: clean}

	err = filepath.WalkDir(path, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == path {
			return nil
		}
		rel, relErr := filepath.Rel(path, filepath.Dir(p))
		if relErr != nil {
			rel = ""
		}
		if rel == "." {
			rel = ""
		}

		if d.IsDir() {
			if parser.IsTrash(d.Name()) {
				sf.Files = append(sf.Files, model.ParsedFile{
					Path:   p,
					RelDir: rel,
					Kind:   model.FileKindTrash,
				})
				return filepath.SkipDir
			}
			return nil
		}

		pf := parser.ParseFile(p, rel)
		// A chapter whose own filename carries no volume marker can still
		// belong to a volume if it's sitting inside a folder that's
		// nothing but a volume marker itself ("Volume 01/Chapter 001.cbz").
		// rel != "" guards against reading the series folder's own name
		// (e.g. "One Piece {MangaDex-...}") as a volume marker for a
		// chapter sitting directly in the series root.
		if pf.Kind == model.FileKindChapterArchive && pf.VolumeNum == nil && rel != "" {
			if volNum, ok := parser.IsVolumeFolderName(filepath.Base(filepath.Dir(p))); ok {
				pf.VolumeNum = &volNum
			}
		}
		sf.Files = append(sf.Files, pf)
		return nil
	})
	if err != nil {
		return model.SeriesFolder{}, fmt.Errorf("scanner: walk %q: %w", path, err)
	}

	return sf, nil
}
