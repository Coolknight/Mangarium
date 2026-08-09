// Package organizer performs every filesystem mutation Mangarium makes to a
// series folder: renaming chapters/volumes with zero-padded numbers,
// grouping chapters into "Volume NN" folders, injecting ComicInfo.xml into
// each archive, and deleting junk files.
//
// It never talks to an external API itself — callers resolve a
// model.SeriesMetadata (via the providers package) and pass it in, so this
// package stays a pure "given files + metadata, arrange them correctly"
// step that's easy to test without network access.
package organizer

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Coolknight/Mangarium/internal/comicinfo"
	"github.com/Coolknight/Mangarium/internal/model"
	"github.com/Coolknight/Mangarium/internal/parser"
)

// Options controls optional behavior of Organize.
type Options struct {
	// DropTrashInsideArchives removes junk entries (Thumbs.db, __MACOSX/*)
	// found zipped up inside an archive while rewriting its ComicInfo.xml.
	DropTrashInsideArchives bool
	// RenameSeriesFolder renames the top-level folder to "<official title>
	// {Provider-ID}" when metadata resolved a different title.
	RenameSeriesFolder bool
}

// DefaultOptions is what the API/task layer uses unless a caller opts out.
func DefaultOptions() Options {
	return Options{DropTrashInsideArchives: true, RenameSeriesFolder: true}
}

// EventKind categorizes a ProgressEvent for the frontend's task log.
type EventKind string

const (
	EventInfo    EventKind = "info"
	EventFile    EventKind = "file"
	EventWarning EventKind = "warning"
	EventError   EventKind = "error"
)

// ProgressEvent is emitted for every discrete unit of work so a caller
// (normally the task manager) can update a persisted progress log.
type ProgressEvent struct {
	Kind    EventKind
	Message string
	// File is set for per-file events; empty for folder-level events.
	File string
}

// ErrStopped is returned by Organize when shouldStop reported true between
// files. It is not a failure: everything processed up to that point was
// completed cleanly (no archive is left half-written), the caller just
// asked to stop before starting the next one.
var ErrStopped = fmt.Errorf("organizer: stopped before completion")

// Organize reorganizes a single series folder: it renames chapters/volumes
// with zero-padded numbers, groups chapters into volume folders, writes
// ComicInfo.xml into every archive it can (currently .cbz/.zip; .cbr/.rar
// archives are renamed and moved into place but left otherwise untouched,
// since there's no free RAR encoder to rewrite them with), and deletes junk
// files.
//
// shouldStop is polled once per archive, only between files — never in the
// middle of rewriting one — so a requested cancellation always leaves every
// archive it touched fully written, never a half-unzipped mess.
//
// Organize returns the series folder's final path (which changes if the
// folder itself was renamed to the official title) and, if it stopped
// early, wraps ErrStopped so callers can distinguish "stopped on request"
// from a real failure.
func Organize(ctx context.Context, sf model.SeriesFolder, md *model.SeriesMetadata, opts Options, progress func(ProgressEvent), shouldStop func() bool) (string, error) {
	if progress == nil {
		progress = func(ProgressEvent) {}
	}
	if shouldStop == nil {
		shouldStop = func() bool { return false }
	}

	folderPath := sf.Path

	// 1. Delete junk found loose in the folder (and anything nested inside
	// junk directories like __MACOSX, already expanded by the scanner).
	for _, f := range sf.Files {
		if f.Kind != model.FileKindTrash {
			continue
		}
		if err := os.RemoveAll(f.Path); err != nil {
			progress(ProgressEvent{Kind: EventWarning, File: f.Path, Message: fmt.Sprintf("could not delete junk file: %v", err)})
			continue
		}
		// EventInfo, not EventFile: junk deletion isn't a unit of the
		// chapter/volume progress count the task manager tracks against
		// TotalFiles (which only counts archives).
		progress(ProgressEvent{Kind: EventInfo, File: f.Path, Message: "deleted junk file"})
	}

	// 2. Rename the series folder itself to the official title, if we
	// resolved one and it differs from what's on disk.
	if opts.RenameSeriesFolder && md != nil && md.Title != "" && sf.Ref != nil {
		newPath, renamed, err := renameSeriesFolder(folderPath, md.Title, *sf.Ref)
		if err != nil {
			progress(ProgressEvent{Kind: EventWarning, Message: fmt.Sprintf("could not rename series folder: %v", err)})
		} else if renamed {
			progress(ProgressEvent{Kind: EventInfo, Message: fmt.Sprintf("renamed series folder to %q", filepath.Base(newPath))})
			folderPath = newPath
		}
	}

	// 3. Remove any poster file a previous Mangarium version downloaded.
	// Reader apps like Kavita can misidentify a loose image file sitting
	// next to the volume folders as a series/chapter of its own, so
	// Mangarium no longer writes one - and cleans up any it wrote before,
	// same as re-running organize on an old library.
	removeStalePoster(folderPath)

	// 4. Fill in volume numbers for chapters that carry no volume signal
	// of their own (filename or containing folder name) using the
	// provider's authoritative chapter->volume mapping, when it has one.
	applyProviderVolumeMapping(sf.Files, md)

	// 5. Figure out zero-padding widths from provider totals, falling back
	// to the highest chapter/volume number actually found on disk.
	chapterWidth, volumeWidth := computeWidths(sf.Files, md)

	volumeArchives, chapterArchives := splitArchives(sf.Files)

	// 6. Whole-volume archives: rename in place at the folder root and
	// inject ComicInfo directly, no subfolder needed.
	for _, f := range volumeArchives {
		if shouldStop() {
			return folderPath, ErrStopped
		}
		if err := processVolumeArchive(f, folderPath, volumeWidth, md, opts, progress); err != nil {
			progress(ProgressEvent{Kind: EventError, File: f.Path, Message: err.Error()})
		}
	}

	// 7. Individual chapters: rename, move into "Volume NN/" if they
	// belong to one, and inject ComicInfo.
	for _, f := range chapterArchives {
		if shouldStop() {
			return folderPath, ErrStopped
		}
		if err := processChapterArchive(f, folderPath, chapterWidth, volumeWidth, md, opts, progress); err != nil {
			progress(ProgressEvent{Kind: EventError, File: f.Path, Message: err.Error()})
		}
	}

	return folderPath, nil
}

// chapterVolumePoint is one provider-known "this chapter number is in this
// volume" data point, used to interpolate volumes for chapters the
// provider has no record of at all - see applyProviderVolumeMapping.
type chapterVolumePoint struct {
	chapter float64
	volume  float64
}

// applyProviderVolumeMapping fills in VolumeNum for chapters that have
// neither their own filename's volume marker nor a containing folder name
// that reads as one, using md.ChapterVolumes (currently only ever
// populated from MangaDex, via GET /manga/{id}/aggregate?includeUnavailable=1
// - see providers.MangaDex.fetchAggregate for why that parameter is
// required to get complete data). It never overrides a VolumeNum already
// set from either of those - both are more direct information about this
// specific local file than provider data is.
//
// Even with that fix, a chapter can still be genuinely uncatalogued by
// MangaDex (too new, or never entered at all). A local chapter with no
// exact match gets interpolated: if the nearest known chapter below it and
// the nearest known chapter above it agree on a volume, everything in
// between gets that volume too. A gap that straddles two different
// volumes' known chapters is a real boundary, not a data gap - it's left
// unmapped rather than guessed at.
func applyProviderVolumeMapping(files []model.ParsedFile, md *model.SeriesMetadata) {
	if md == nil || len(md.ChapterVolumes) == 0 {
		return
	}

	lookup := make(map[float64]float64, len(md.ChapterVolumes))
	known := make([]chapterVolumePoint, 0, len(md.ChapterVolumes))
	for chStr, volStr := range md.ChapterVolumes {
		ch, chErr := strconv.ParseFloat(chStr, 64)
		vol, volErr := strconv.ParseFloat(volStr, 64)
		if chErr == nil && volErr == nil {
			lookup[ch] = vol
			known = append(known, chapterVolumePoint{chapter: ch, volume: vol})
		}
	}
	sort.Slice(known, func(i, j int) bool { return known[i].chapter < known[j].chapter })

	for i := range files {
		f := &files[i]
		if f.Kind != model.FileKindChapterArchive || f.VolumeNum != nil || f.ChapterNum == nil {
			continue
		}
		if vol, ok := lookup[*f.ChapterNum]; ok {
			v := vol
			f.VolumeNum = &v
			continue
		}
		if vol, ok := interpolateVolume(known, *f.ChapterNum); ok {
			v := vol
			f.VolumeNum = &v
		}
	}
}

// interpolateVolume reports the volume shared by the known chapters
// immediately below and above ch, if any. known must be sorted by
// chapter ascending.
func interpolateVolume(known []chapterVolumePoint, ch float64) (float64, bool) {
	var lo, hi *chapterVolumePoint
	for i := range known {
		if known[i].chapter < ch {
			lo = &known[i]
		}
		if known[i].chapter > ch {
			hi = &known[i]
			break // known is sorted, so this is the closest chapter above ch
		}
	}
	if lo == nil || hi == nil || lo.volume != hi.volume {
		return 0, false
	}
	return lo.volume, true
}

// computeWidths decides how many digits chapter/volume numbers should be
// zero-padded to. Provider totals are preferred; if unknown (e.g. AniList
// reports null chapters/volumes for an ongoing series) it falls back to the
// largest number actually observed among the folder's files. The minimum
// widths (3 for chapters, 2 for volumes) match common library conventions
// even for short series.
func computeWidths(files []model.ParsedFile, md *model.SeriesMetadata) (chapterWidth, volumeWidth int) {
	maxCh, maxVol := 0.0, 0.0
	for _, f := range files {
		if f.ChapterNum != nil && *f.ChapterNum > maxCh {
			maxCh = *f.ChapterNum
		}
		if f.VolumeNum != nil && *f.VolumeNum > maxVol {
			maxVol = *f.VolumeNum
		}
	}

	chTotal := int(math.Ceil(maxCh))
	volTotal := int(math.Ceil(maxVol))
	if md != nil {
		if md.TotalChapters > chTotal {
			chTotal = md.TotalChapters
		}
		if md.TotalVolumes > volTotal {
			volTotal = md.TotalVolumes
		}
	}

	chapterWidth = len(strconv.Itoa(chTotal))
	if chapterWidth < 3 {
		chapterWidth = 3
	}
	volumeWidth = len(strconv.Itoa(volTotal))
	if volumeWidth < 2 {
		volumeWidth = 2
	}
	return chapterWidth, volumeWidth
}

func splitArchives(files []model.ParsedFile) (volumes, chapters []model.ParsedFile) {
	for _, f := range files {
		switch f.Kind {
		case model.FileKindVolumeArchive:
			volumes = append(volumes, f)
		case model.FileKindChapterArchive:
			chapters = append(chapters, f)
		}
	}
	// Process in numeric order so log output (and any partial-progress
	// cancellation) reads naturally from Volume/Chapter 1 upward.
	sort.Slice(volumes, func(i, j int) bool { return numOrZero(volumes[i].VolumeNum) < numOrZero(volumes[j].VolumeNum) })
	sort.Slice(chapters, func(i, j int) bool { return numOrZero(chapters[i].ChapterNum) < numOrZero(chapters[j].ChapterNum) })
	return volumes, chapters
}

func numOrZero(f *float64) float64 {
	if f == nil {
		return 0
	}
	return *f
}

// formatNumber zero-pads the integer part of n to width digits and, if n
// has a fractional part (a scanlation "split chapter" like 32.5), appends
// it verbatim: formatNumber(32, 3) -> "032", formatNumber(32.5, 3) -> "032.5".
func formatNumber(n float64, width int) string {
	intPart := math.Floor(n)
	base := fmt.Sprintf("%0*d", width, int64(intPart))
	// Round to 4 decimal places first: filenames like "32.2" parse back to
	// a float64 that isn't exactly 0.2 (32.2 - 32 == 0.19999999999999929),
	// and formatting that raw would print "032.19999999999999929".
	frac := math.Round((n-intPart)*10000) / 10000
	if frac == 0 {
		return base
	}
	fracStr := strconv.FormatFloat(frac, 'f', -1, 64) // e.g. "0.5"
	fracStr = strings.TrimPrefix(fracStr, "0.")
	return base + "." + fracStr
}

func volumeFolderName(volNum float64, width int) string {
	return "Volume " + formatNumber(volNum, width)
}

// renameSeriesFolder renames folderPath so its base name is
// "<title> {Provider-ID}", unless it already is. It refuses to overwrite an
// existing directory at the destination.
func renameSeriesFolder(folderPath, title string, ref model.SeriesRef) (newPath string, renamed bool, err error) {
	wantName := strings.TrimSpace(title) + " " + parser.FormatFolderTag(ref)
	if filepath.Base(folderPath) == wantName {
		return folderPath, false, nil
	}
	dest := filepath.Join(filepath.Dir(folderPath), sanitizeFileName(wantName))
	if dest == folderPath {
		return folderPath, false, nil
	}
	if _, statErr := os.Stat(dest); statErr == nil {
		return folderPath, false, fmt.Errorf("destination %q already exists", dest)
	}
	if err := os.Rename(folderPath, dest); err != nil {
		return folderPath, false, err
	}
	return dest, true, nil
}

// sanitizeFileName strips characters that are invalid in Windows/macOS/Linux
// file names, since API titles can contain ":" (subtitle separators) or
// other punctuation that's fine on a webpage but not in a path segment.
func sanitizeFileName(name string) string {
	replacer := strings.NewReplacer(
		"/", "-", "\\", "-", ":", " -", "*", "", "?", "",
		"\"", "'", "<", "(", ">", ")", "|", "-",
	)
	name = replacer.Replace(name)
	return strings.TrimSpace(name)
}

// currentPath resolves where a scanned file actually lives right now. It
// can differ from f.Path (captured when the folder was scanned, before
// Organize ran) if the series folder itself got renamed to the official
// title in the meantime: os.Rename moves the whole directory in one shot,
// so every file's true location is folderRoot (the up-to-date root) plus
// its relative directory plus its own base name - never the stale
// absolute path recorded at scan time.
func currentPath(folderRoot string, f model.ParsedFile) string {
	return filepath.Join(folderRoot, f.RelDir, filepath.Base(f.Path))
}

func processVolumeArchive(f model.ParsedFile, folderRoot string, volumeWidth int, md *model.SeriesMetadata, opts Options, progress func(ProgressEvent)) error {
	srcPath := currentPath(folderRoot, f)
	volNum := numOrZero(f.VolumeNum)
	newBase := volumeFolderName(volNum, volumeWidth) + f.Ext
	destPath := filepath.Join(folderRoot, newBase)

	if err := writeComicInfoIfSupported(srcPath, md, "", int(volNum), opts); err != nil {
		progress(ProgressEvent{Kind: EventWarning, File: srcPath, Message: err.Error()})
	}

	if err := moveFile(srcPath, destPath); err != nil {
		return fmt.Errorf("move %q -> %q: %w", srcPath, destPath, err)
	}
	progress(ProgressEvent{Kind: EventFile, File: destPath, Message: fmt.Sprintf("organized volume archive as %q", newBase)})
	return nil
}

func processChapterArchive(f model.ParsedFile, folderRoot string, chapterWidth, volumeWidth int, md *model.SeriesMetadata, opts Options, progress func(ProgressEvent)) error {
	srcPath := currentPath(folderRoot, f)
	chNum := numOrZero(f.ChapterNum)
	newBase := "Chapter " + formatNumber(chNum, chapterWidth) + f.Ext

	destDir := folderRoot
	if f.VolumeNum != nil {
		destDir = filepath.Join(folderRoot, volumeFolderName(*f.VolumeNum, volumeWidth))
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return fmt.Errorf("create volume folder %q: %w", destDir, err)
		}
	}
	destPath := filepath.Join(destDir, newBase)

	numberStr := formatNumber(chNum, 0)
	var volPtr int
	if f.VolumeNum != nil {
		volPtr = int(*f.VolumeNum)
	}
	if err := writeComicInfoIfSupported(srcPath, md, numberStr, volPtr, opts); err != nil {
		progress(ProgressEvent{Kind: EventWarning, File: srcPath, Message: err.Error()})
	}

	if err := moveFile(srcPath, destPath); err != nil {
		return fmt.Errorf("move %q -> %q: %w", srcPath, destPath, err)
	}
	progress(ProgressEvent{Kind: EventFile, File: destPath, Message: fmt.Sprintf("organized chapter %q as %q", srcPath, newBase)})
	return nil
}

// writeComicInfoIfSupported injects ComicInfo.xml into archivePath if it's
// a zip-based (.cbz/.zip) archive. RAR-based archives (.cbr/.rar) are left
// untouched here — there is no actively maintained free RAR encoder, so
// they're still renamed/moved into place by the caller, just without
// metadata written into them. See README for the suggested workaround
// (convert to .cbz with an external tool first).
func writeComicInfoIfSupported(archivePath string, md *model.SeriesMetadata, number string, volume int, opts Options) error {
	ext := strings.ToLower(filepath.Ext(archivePath))
	if ext != ".cbz" && ext != ".zip" {
		return fmt.Errorf("skipping ComicInfo for %q: %s archives can't be rewritten (no free RAR encoder)", filepath.Base(archivePath), ext)
	}

	existing, err := comicinfo.ReadFromZip(archivePath)
	if err != nil {
		return fmt.Errorf("read existing ComicInfo from %q: %w", filepath.Base(archivePath), err)
	}

	pageCount, err := comicinfo.CountPages(archivePath)
	if err != nil {
		pageCount = 0
	}

	incoming := &comicinfo.ComicInfo{Number: number, Volume: volume, PageCount: pageCount}
	if md != nil {
		incoming.Series = md.Title
		incoming.Summary = md.Summary
		incoming.Writer = md.Writer
		incoming.Publisher = md.Publisher
		incoming.Genre = strings.Join(md.Genres, ", ")
		incoming.Web = md.SiteURL
		incoming.Year = md.Year
		incoming.Count = md.TotalChapters
		incoming.LanguageISO = "en"
		incoming.Manga = "YesAndRightToLeft"
	}

	merged := comicinfo.Merge(existing, incoming)
	// The provider never tells us a per-file page count, so always keep the
	// freshly counted one instead of a stale value merge might have kept.
	if pageCount > 0 {
		merged.PageCount = pageCount
	}

	return comicinfo.WriteToZip(archivePath, merged, opts.DropTrashInsideArchives)
}

// moveFile renames src to dst, falling back to a copy+delete if they're on
// different filesystems/volumes (os.Rename fails with EXDEV in that case,
// e.g. a Docker bind mount spanning two host filesystems).
func moveFile(src, dst string) error {
	if src == dst {
		return nil
	}
	// os.Rename silently replaces an existing dst on POSIX systems - if
	// two different source files ever compute the same organized name
	// (a mis-parsed chapter/volume number, or a genuine duplicate under a
	// different original filename), that would destroy one of them with
	// no warning. Refuse instead: leave both files exactly where they are
	// and surface it as an error so the user can sort out the duplicate.
	if _, err := os.Stat(dst); err == nil {
		return fmt.Errorf("refusing to overwrite existing %q with %q - two files appear to have parsed to the same chapter/volume number; check for a duplicate or a chapter number Mangarium misread", dst, src)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("stat %q: %w", dst, err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-device fallback.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	return os.Remove(src)
}

// removeStalePoster deletes a "poster.<ext>" file, if any, from a folder
// organized by a Mangarium version that used to download one.
func removeStalePoster(destDir string) {
	for _, ext := range []string{".jpg", ".jpeg", ".png", ".webp", ".gif"} {
		_ = os.Remove(filepath.Join(destDir, "poster"+ext))
	}
}
