// Package model holds the plain data types shared across Mangarium's
// packages (scanner, parser, providers, organizer, task, api). Keeping them
// in one leaf package avoids import cycles between the packages that
// produce and consume them.
package model

// ProviderName identifies which external metadata source a series is
// linked to.
type ProviderName string

const (
	ProviderAniList      ProviderName = "AniList"
	ProviderMangaDex     ProviderName = "MangaDex"
	ProviderMangaUpdates ProviderName = "MangaUpdates"
	// ProviderComicVine and ProviderMetron cover Western comics/graphic
	// novels, which the manga-focused providers above don't catalog. Both
	// require credentials (see internal/providers), so unlike the other
	// three they're only registered - and only show up as available to
	// the frontend - when their env vars are actually configured.
	ProviderComicVine ProviderName = "ComicVine"
	ProviderMetron    ProviderName = "Metron"
)

// AllProviders lists every supported provider, in lookup priority order.
var AllProviders = []ProviderName{ProviderAniList, ProviderMangaDex, ProviderMangaUpdates, ProviderComicVine, ProviderMetron}

// SeriesRef is the "{Provider-ID}" tag parsed out of a folder name, e.g.
// "Dragon Ball {AniList-223}" -> {Provider: AniList, ID: "223"}.
//
// IDs are kept as opaque strings because the providers use different ID
// spaces: AniList and MangaUpdates use small integers, MangaDex uses a UUID.
type SeriesRef struct {
	Provider ProviderName `json:"provider"`
	ID       string       `json:"id"`
}

// SeriesStatus is a normalized publication status across providers.
type SeriesStatus string

const (
	StatusUnknown   SeriesStatus = "unknown"
	StatusOngoing   SeriesStatus = "ongoing"
	StatusCompleted SeriesStatus = "completed"
	StatusHiatus    SeriesStatus = "hiatus"
	StatusCancelled SeriesStatus = "cancelled"
)

// SeriesMetadata is the normalized result of querying a provider for a
// series. Numeric counts are 0 when the provider doesn't know/report them.
type SeriesMetadata struct {
	Ref             SeriesRef    `json:"ref"`
	Title           string       `json:"title"`
	AlternateTitles []string     `json:"alternateTitles,omitempty"`
	TotalChapters   int          `json:"totalChapters"`
	TotalVolumes    int          `json:"totalVolumes"`
	Status          SeriesStatus `json:"status"`
	CoverImageURL   string       `json:"coverImageUrl,omitempty"`
	SiteURL         string       `json:"siteUrl,omitempty"`
	Genres          []string     `json:"genres,omitempty"`
	Summary         string       `json:"summary,omitempty"`
	Writer          string       `json:"writer,omitempty"`
	Publisher       string       `json:"publisher,omitempty"`
	Year            int          `json:"year,omitempty"`

	// ChapterVolumes maps a chapter number (as a decimal string exactly as
	// the provider gave it, e.g. "57" or "57.1") to the volume it belongs
	// to, for providers that expose this - currently only MangaDex's
	// aggregate endpoint. Keyed by string rather than float64 because a
	// float64 map can't round-trip through encoding/json (used to cache
	// this struct in SQLite); organizer.go parses both sides when matching
	// it against a scanned file's own chapter number. A filename's own
	// volume marker, or the name of the folder it's already sitting in,
	// always takes priority over this - it's a fallback for chapters that
	// carry no local volume signal at all.
	ChapterVolumes map[string]string `json:"chapterVolumes,omitempty"`

	// Warnings holds non-fatal problems a provider hit while resolving
	// this series - e.g. MangaDex's chapter/volume aggregate call failing
	// while the main series lookup still succeeded. FetchSeries returning
	// a nil error only means the LOOKUP succeeded well enough to identify
	// the series; it doesn't mean every field got populated. Without this,
	// a partial failure like that one was completely silent: the task log
	// would show a normal "resolved series metadata" message and then
	// simply never mention volumes again, with no indication anything had
	// gone wrong. The task manager surfaces each of these as a warning in
	// the task's log.
	Warnings []string `json:"warnings,omitempty"`
}

// FileKind classifies a file found inside a series folder.
type FileKind int

const (
	FileKindUnknown FileKind = iota
	// FileKindChapterArchive is a single-chapter archive (.cbz/.zip/.cbr/.rar).
	FileKindChapterArchive
	// FileKindVolumeArchive is an archive that already bundles a whole volume.
	FileKindVolumeArchive
	// FileKindTrash is a junk file we should delete (Thumbs.db, .DS_Store, ...).
	FileKindTrash
	// FileKindOther is anything we found but don't act on (nfo, txt, images...).
	FileKindOther
)

func (k FileKind) String() string {
	switch k {
	case FileKindChapterArchive:
		return "chapter"
	case FileKindVolumeArchive:
		return "volume"
	case FileKindTrash:
		return "trash"
	case FileKindOther:
		return "other"
	default:
		return "unknown"
	}
}

// ParsedFile is a file inside a series folder after parser.go has extracted
// whatever chapter/volume numbering it could find from its name.
type ParsedFile struct {
	// Path is the file's current absolute path on disk.
	Path string
	// RelDir is the path of the directory containing Path, relative to the
	// series folder root ("" if directly inside the series folder).
	RelDir string
	Kind   FileKind

	// VolumeNum is set when the filename indicates a volume grouping
	// (e.g. "Vol.01 Ch.004" or a folder already named "Volume 01").
	VolumeNum *float64
	// ChapterNum is set when the filename indicates a single chapter number.
	// Nil for FileKindVolumeArchive entries that represent a whole volume.
	ChapterNum *float64

	// Ext is the lowercase file extension including the leading dot.
	Ext string
}

// SeriesFolder is a directory the scanner identified as (potentially)
// containing a single series, along with every file found inside it.
type SeriesFolder struct {
	// Path is the absolute path to the series folder.
	Path string
	// Name is the folder's base name, unmodified.
	Name string
	// Ref is non-nil when a "{Provider-ID}" tag was found in Name.
	Ref *SeriesRef
	// CleanTitle is Name with the provider tag (and surrounding
	// whitespace/brackets) stripped out.
	CleanTitle string
	Files      []ParsedFile
}

// SearchResult is one hit from a provider's series search - enough to show
// a picker in the UI (title, cover, a rough date/status) without needing a
// second full metadata fetch just to render a result card.
type SearchResult struct {
	Ref           SeriesRef    `json:"ref"`
	Title         string       `json:"title"`
	CoverImageURL string       `json:"coverImageUrl,omitempty"`
	Year          int          `json:"year,omitempty"`
	Status        SeriesStatus `json:"status,omitempty"`
}
