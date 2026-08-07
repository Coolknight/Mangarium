// Package parser turns messy, inconsistent scanlation/scan file and folder
// names into structured data: a provider tag on a series folder, and a
// volume/chapter number on a file inside it.
//
// Manga release groups do not agree on a single naming convention, so this
// package favors a small set of well-tested heuristics over trying to
// handle every possible format. See parser_test.go for the exact patterns
// it's known to handle.
package parser

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/Coolknight/Mangarium/internal/model"
)

// ArchiveExtensions are the file extensions treated as comic/manga archives.
var ArchiveExtensions = map[string]bool{
	".cbz": true,
	".cbr": true,
	".zip": true,
	".rar": true,
	".cb7": true,
	".7z":  true,
}

// trashNames are exact (case-insensitive) file/directory names that are
// always considered junk, regardless of where they appear in a series
// folder.
var trashNames = map[string]bool{
	"thumbs.db":   true,
	"ehthumbs.db": true,
	"desktop.ini": true,
	".ds_store":   true,
	"__macosx":    true,
	".directory":  true,
	"icon\r":      true,
}

// tagRe matches a provider tag suffix on a folder name, e.g.
// "Dragon Ball {AniList-223}" or "One Piece {MangaDex-a1eb...-uuid}".
var tagRe = regexp.MustCompile(`(?i)\{\s*(anilist|mangadex|mangaupdates)\s*-\s*([a-z0-9][a-z0-9-]*)\s*\}`)

var providerCanonical = map[string]model.ProviderName{
	"anilist":      model.ProviderAniList,
	"mangadex":     model.ProviderMangaDex,
	"mangaupdates": model.ProviderMangaUpdates,
}

// ParseFolderTag extracts a "{Provider-ID}" tag from a series folder name.
// It returns the parsed ref (nil if no tag is present) and the folder name
// with the tag removed and whitespace/separators tidied up, suitable for
// display or as a fallback search title.
func ParseFolderTag(folderName string) (*model.SeriesRef, string) {
	loc := tagRe.FindStringSubmatchIndex(folderName)
	if loc == nil {
		return nil, strings.TrimSpace(folderName)
	}
	provider := providerCanonical[strings.ToLower(folderName[loc[2]:loc[3]])]
	id := folderName[loc[4]:loc[5]]

	clean := folderName[:loc[0]] + folderName[loc[1]:]
	clean = strings.TrimSpace(clean)
	clean = strings.Trim(clean, "-_. ")
	clean = strings.TrimSpace(clean)

	return &model.SeriesRef{Provider: provider, ID: id}, clean
}

// FormatFolderTag builds the "{Provider-ID}" suffix for a given ref, e.g.
// FormatFolderTag(SeriesRef{AniList, "223"}) -> "{AniList-223}".
func FormatFolderTag(ref model.SeriesRef) string {
	return "{" + string(ref.Provider) + "-" + ref.ID + "}"
}

// IsTrash reports whether a file or directory base name is junk that should
// be deleted rather than organized (OS metadata files, thumbnail caches...).
func IsTrash(baseName string) bool {
	return trashNames[strings.ToLower(baseName)]
}

// decimalSep matches either a "." or "," as the fractional separator in a
// split-chapter number ("032.5" or, common in Spanish/European-language
// releases, "032,5"). findNumber normalizes a "," match back to "." before
// parsing, since strconv.ParseFloat only accepts the latter.
const decimalSep = `[.,]`

var (
	// "Vol.01", "Volume 12", "v03" - NOT matching bare words like
	// "Voltage" because the optional "ol"/"olume" must be followed
	// immediately by digits (via the mandatory capture group).
	volRe = regexp.MustCompile(`(?i)\bv(?:ol(?:ume)?)?\.?\s*(\d{1,4}(?:` + decimalSep + `\d+)?)\b`)

	// "Ch.001", "Chapter 12", "c045", "c045.5"
	chRe = regexp.MustCompile(`(?i)\bc(?:h(?:apter)?)?\.?\s*(\d{1,4}(?:` + decimalSep + `\d+)?)\b`)

	// Fallback bare-number pattern used only when no vol/ch keyword is
	// found: "045.cbz", "Naruto - 045.5.cbz". Deliberately excludes
	// tokens immediately preceded by a letter (e.g. "p012", "1920x1080")
	// by requiring a non-word boundary on both sides.
	bareNumRe = regexp.MustCompile(`(?:^|[\s\-_])(\d{1,4}(?:` + decimalSep + `\d+)?)(?:[\s\-_.]|$)`)

	bracketedRe = regexp.MustCompile(`\[[^\]]*\]|\([^)]*\)`)
)

// ParseFile inspects a single file's base name (and its extension) and
// extracts whatever chapter/volume numbering it can find. path is the
// file's full path; relDir is its directory relative to the series folder
// root (empty string if directly inside it).
func ParseFile(path, relDir string) model.ParsedFile {
	base := filepath.Base(path)
	ext := strings.ToLower(filepath.Ext(base))

	pf := model.ParsedFile{Path: path, RelDir: relDir, Ext: ext}

	if IsTrash(base) {
		pf.Kind = model.FileKindTrash
		return pf
	}
	if !ArchiveExtensions[ext] {
		pf.Kind = model.FileKindOther
		return pf
	}

	name := strings.TrimSuffix(base, ext)

	volNum, hasVol := findNumber(volRe, name)
	chNum, hasCh := findNumber(chRe, name)

	switch {
	case hasCh:
		pf.Kind = model.FileKindChapterArchive
		pf.ChapterNum = &chNum
		if hasVol {
			pf.VolumeNum = &volNum
		}
	case hasVol && !hasCh:
		// A volume number with no chapter marker means the archive is the
		// whole volume (e.g. "Dragon Ball Vol.01.cbz").
		pf.Kind = model.FileKindVolumeArchive
		pf.VolumeNum = &volNum
	default:
		// No explicit keyword. Fall back to a bare number, stripping
		// bracketed release-group/page tags first so we don't pick up
		// page counts or resolutions from them.
		stripped := bracketedRe.ReplaceAllString(name, " ")
		if n, ok := findNumber(bareNumRe, stripped); ok {
			pf.Kind = model.FileKindChapterArchive
			pf.ChapterNum = &n
		} else {
			pf.Kind = model.FileKindOther
		}
	}

	return pf
}

// findNumber returns the last regex match in s (release groups commonly put
// the chapter number closer to the end, after the series title) parsed as a
// float64, and whether a match was found at all.
func findNumber(re *regexp.Regexp, s string) (float64, bool) {
	matches := re.FindAllStringSubmatch(s, -1)
	if len(matches) == 0 {
		return 0, false
	}
	last := matches[len(matches)-1]
	n, err := strconv.ParseFloat(strings.Replace(last[1], ",", ".", 1), 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

// volumeFolderNameRe matches an entire directory name that's just a volume
// marker - "Volume 01", "Volume1", "Vol 01", "Vol.1", "Vol. 01", "V1", and
// so on. Unlike volRe (which finds a volume marker inside a longer
// filename), this is anchored start-to-end: the whole name has to be the
// marker, since it's used to recognize a folder that exists purely to
// group a volume's chapters, not to pull a volume number out of some other
// kind of folder name.
var volumeFolderNameRe = regexp.MustCompile(`(?i)^v(?:ol(?:ume)?)?\.?\s*0*(\d+(?:` + decimalSep + `\d+)?)$`)

// IsVolumeFolderName reports whether a directory name is entirely a volume
// marker - one Mangarium itself would create ("Volume 01"), or one from an
// existing, already-organized library ("Vol.1", "Vol 01", "V1", ...) - so
// chapters found inside it can be grouped into that volume even when their
// own filenames carry no volume marker at all.
func IsVolumeFolderName(name string) (float64, bool) {
	m := volumeFolderNameRe.FindStringSubmatch(strings.TrimSpace(name))
	if m == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
	if err != nil {
		return 0, false
	}
	return n, true
}
