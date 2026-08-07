// Package comicinfo reads and writes ComicInfo.xml — the metadata sidecar
// format understood by Komga, Kavita, ComicRack and most other comic/manga
// readers — directly inside .cbz (zip) archives.
//
// Go's archive/zip package can only append entries to a zip or read one; it
// cannot edit a single entry in place. So WriteToZip rebuilds the whole
// archive into a temp file (copying every entry unchanged except the old
// ComicInfo.xml, which is dropped and replaced) and atomically renames the
// temp file over the original once it's fully written. This also gives us
// a natural place to drop trash entries like Thumbs.db or __MACOSX/* that
// got zipped up by mistake.
package comicinfo

import (
	"archive/zip"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Coolknight/Mangarium/internal/parser"
)

const fileName = "ComicInfo.xml"

// ComicInfo mirrors the widely-used ComicInfo.xml schema (v2.x). Only the
// fields Mangarium populates are declared; anything else already present in
// a file survives a read-merge-write round trip because Merge starts from
// the existing struct and only overwrites fields incoming actually sets.
type ComicInfo struct {
	XMLName  xml.Name `xml:"ComicInfo"`
	XMLNSXsd string   `xml:"xmlns:xsd,attr,omitempty"`
	XMLNSXsi string   `xml:"xmlns:xsi,attr,omitempty"`

	Title   string `xml:"Title,omitempty"`
	Series  string `xml:"Series,omitempty"`
	Number  string `xml:"Number,omitempty"` // string: chapter numbers can be decimal ("32.5")
	Volume  int    `xml:"Volume,omitempty"`
	Count   int    `xml:"Count,omitempty"` // total chapter/issue count in the series
	Summary string `xml:"Summary,omitempty"`
	Notes   string `xml:"Notes,omitempty"`

	Year  int `xml:"Year,omitempty"`
	Month int `xml:"Month,omitempty"`
	Day   int `xml:"Day,omitempty"`

	Writer    string `xml:"Writer,omitempty"`
	Publisher string `xml:"Publisher,omitempty"`
	Genre     string `xml:"Genre,omitempty"`
	Web       string `xml:"Web,omitempty"`

	PageCount   int    `xml:"PageCount,omitempty"`
	LanguageISO string `xml:"LanguageISO,omitempty"`
	Manga       string `xml:"Manga,omitempty"` // "Yes", "No", or "YesAndRightToLeft"
	AgeRating   string `xml:"AgeRating,omitempty"`
	SeriesGroup string `xml:"SeriesGroup,omitempty"`
}

var imageExts = map[string]bool{
	".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true, ".bmp": true, ".avif": true,
}

// ReadFromZip returns the ComicInfo.xml already inside a .cbz/.zip archive.
// It returns (nil, nil) — not an error — when the archive has no
// ComicInfo.xml, which is the common case for freshly downloaded chapters.
func ReadFromZip(archivePath string) (*ComicInfo, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("comicinfo: open %q: %w", archivePath, err)
	}
	defer r.Close()

	for _, f := range r.File {
		if !strings.EqualFold(filepath.Base(f.Name), fileName) {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("comicinfo: open %s in %q: %w", fileName, archivePath, err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			return nil, fmt.Errorf("comicinfo: read %s in %q: %w", fileName, archivePath, err)
		}
		var ci ComicInfo
		if err := xml.Unmarshal(data, &ci); err != nil {
			return nil, fmt.Errorf("comicinfo: parse %s in %q: %w", fileName, archivePath, err)
		}
		return &ci, nil
	}
	return nil, nil
}

// CountPages counts the image entries in an archive, for filling in
// PageCount when neither the existing file nor the provider tells us.
func CountPages(archivePath string) (int, error) {
	r, err := zip.OpenReader(archivePath)
	if err != nil {
		return 0, fmt.Errorf("comicinfo: open %q: %w", archivePath, err)
	}
	defer r.Close()

	count := 0
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if imageExts[strings.ToLower(filepath.Ext(f.Name))] {
			count++
		}
	}
	return count, nil
}

// Merge combines a ComicInfo already present in a file (existing, may be
// nil) with freshly fetched provider data (incoming, may be nil). incoming
// wins field-by-field whenever it has a non-zero/non-empty value; anything
// only existing has (e.g. fields a previous tool wrote that Mangarium
// doesn't fetch from a provider) is preserved. Never returns nil.
func Merge(existing, incoming *ComicInfo) *ComicInfo {
	result := &ComicInfo{}
	if existing != nil {
		*result = *existing
	}

	if incoming != nil {
		if incoming.Title != "" {
			result.Title = incoming.Title
		}
		if incoming.Series != "" {
			result.Series = incoming.Series
		}
		if incoming.Number != "" {
			result.Number = incoming.Number
		}
		if incoming.Volume != 0 {
			result.Volume = incoming.Volume
		}
		if incoming.Count != 0 {
			result.Count = incoming.Count
		}
		if incoming.Summary != "" {
			result.Summary = incoming.Summary
		}
		if incoming.Notes != "" {
			result.Notes = incoming.Notes
		}
		if incoming.Year != 0 {
			result.Year = incoming.Year
		}
		if incoming.Month != 0 {
			result.Month = incoming.Month
		}
		if incoming.Day != 0 {
			result.Day = incoming.Day
		}
		if incoming.Writer != "" {
			result.Writer = incoming.Writer
		}
		if incoming.Publisher != "" {
			result.Publisher = incoming.Publisher
		}
		if incoming.Genre != "" {
			result.Genre = incoming.Genre
		}
		if incoming.Web != "" {
			result.Web = incoming.Web
		}
		if incoming.PageCount != 0 {
			result.PageCount = incoming.PageCount
		}
		if incoming.LanguageISO != "" {
			result.LanguageISO = incoming.LanguageISO
		}
		if incoming.Manga != "" {
			result.Manga = incoming.Manga
		}
		if incoming.AgeRating != "" {
			result.AgeRating = incoming.AgeRating
		}
		if incoming.SeriesGroup != "" {
			result.SeriesGroup = incoming.SeriesGroup
		}
	}

	result.XMLName = xml.Name{Local: "ComicInfo"}
	result.XMLNSXsd = "http://www.w3.org/2001/XMLSchema"
	result.XMLNSXsi = "http://www.w3.org/2001/XMLSchema-instance"
	return result
}

// WriteToZip writes info as ComicInfo.xml into archivePath, replacing any
// existing entry, and atomically replaces the original file only once the
// rebuilt archive has been fully and successfully written to a temp file.
// If dropTrash is true, junk entries (Thumbs.db, __MACOSX/*, .DS_Store...)
// found anywhere in the archive are skipped in the same pass.
func WriteToZip(archivePath string, info *ComicInfo, dropTrash bool) (err error) {
	src, err := zip.OpenReader(archivePath)
	if err != nil {
		return fmt.Errorf("comicinfo: open %q: %w", archivePath, err)
	}
	defer src.Close()

	tmp, err := os.CreateTemp(filepath.Dir(archivePath), ".mangarium-tmp-*.cbz")
	if err != nil {
		return fmt.Errorf("comicinfo: create temp file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		if err != nil {
			tmp.Close()
			os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmp)

	for _, f := range src.File {
		if strings.EqualFold(filepath.Base(f.Name), fileName) {
			continue // dropped here; replaced with the merged version below
		}
		if dropTrash && isTrashEntry(f.Name) {
			continue
		}
		if err = copyZipEntry(zw, f); err != nil {
			return fmt.Errorf("comicinfo: copy entry %q from %q: %w", f.Name, archivePath, err)
		}
	}

	xmlData, err := xml.MarshalIndent(info, "", "  ")
	if err != nil {
		return fmt.Errorf("comicinfo: marshal xml: %w", err)
	}
	xmlData = append([]byte(xml.Header), xmlData...)

	w, err := zw.Create(fileName)
	if err != nil {
		return fmt.Errorf("comicinfo: create %s entry: %w", fileName, err)
	}
	if _, err = w.Write(xmlData); err != nil {
		return fmt.Errorf("comicinfo: write %s entry: %w", fileName, err)
	}

	if err = zw.Close(); err != nil {
		return fmt.Errorf("comicinfo: finalize archive: %w", err)
	}
	if err = tmp.Close(); err != nil {
		return fmt.Errorf("comicinfo: close temp file: %w", err)
	}
	if err = src.Close(); err != nil {
		return fmt.Errorf("comicinfo: close source archive: %w", err)
	}
	if err = os.Rename(tmpPath, archivePath); err != nil {
		return fmt.Errorf("comicinfo: replace %q: %w", archivePath, err)
	}
	return nil
}

func copyZipEntry(zw *zip.Writer, f *zip.File) error {
	// Copy the header rather than reusing f.FileHeader directly, and clear
	// its precomputed CRC32/size fields. Reusing them as-is trips an
	// internal consistency check in archive/zip for some method/flag
	// combinations (observed with STORE-method entries written by other
	// zip tools), surfacing as a spurious "checksum error" during Write
	// even though the bytes being copied are correct. Clearing them and
	// setting the data-descriptor flag makes the writer (re)compute both
	// from what we actually write, which is always safe.
	fh := f.FileHeader
	fh.CRC32 = 0
	fh.CompressedSize64 = 0
	fh.UncompressedSize64 = 0
	fh.Flags |= 0x8

	w, err := zw.CreateHeader(&fh)
	if err != nil {
		return err
	}
	if f.FileInfo().IsDir() {
		return nil
	}
	r, err := f.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	_, err = io.Copy(w, r)
	return err
}

// isTrashEntry reports whether any path segment of a zip entry name is a
// known junk file/directory (so nested "__MACOSX/foo/Thumbs.db" is caught
// via either segment).
func isTrashEntry(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part != "" && parser.IsTrash(part) {
			return true
		}
	}
	return false
}
