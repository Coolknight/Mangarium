package parser

import (
	"testing"

	"github.com/Coolknight/Mangarium/internal/model"
)

func TestParseFolderTag(t *testing.T) {
	cases := []struct {
		name      string
		wantRef   *model.SeriesRef
		wantClean string
	}{
		{"Dragon Ball {AniList-223}", &model.SeriesRef{Provider: model.ProviderAniList, ID: "223"}, "Dragon Ball"},
		{"One Piece {mangadex-a1c93729-fc5e-4e70-89a0-fbe1a0e3e2f2}", &model.SeriesRef{Provider: model.ProviderMangaDex, ID: "a1c93729-fc5e-4e70-89a0-fbe1a0e3e2f2"}, "One Piece"},
		{"Berserk {MangaUpdates-3}", &model.SeriesRef{Provider: model.ProviderMangaUpdates, ID: "3"}, "Berserk"},
		{"Batman {ComicVine-4050-1234}", &model.SeriesRef{Provider: model.ProviderComicVine, ID: "4050-1234"}, "Batman"},
		{"Saga {Metron-1234}", &model.SeriesRef{Provider: model.ProviderMetron, ID: "1234"}, "Saga"},
		{"Naruto", nil, "Naruto"},
	}
	for _, c := range cases {
		ref, clean := ParseFolderTag(c.name)
		if c.wantRef == nil {
			if ref != nil {
				t.Errorf("ParseFolderTag(%q) ref = %+v, want nil", c.name, ref)
			}
		} else {
			if ref == nil || *ref != *c.wantRef {
				t.Errorf("ParseFolderTag(%q) ref = %+v, want %+v", c.name, ref, c.wantRef)
			}
		}
		if clean != c.wantClean {
			t.Errorf("ParseFolderTag(%q) clean = %q, want %q", c.name, clean, c.wantClean)
		}
	}
}

func TestParseFile(t *testing.T) {
	f := func(n float64) *float64 { return &n }

	cases := []struct {
		name       string
		wantKind   model.FileKind
		wantVolume *float64
		wantCh     *float64
	}{
		{"Dragon Ball - c001 (v01) - p000 [Group].cbz", model.FileKindChapterArchive, f(1), f(1)},
		{"One Piece c1032.cbz", model.FileKindChapterArchive, nil, f(1032)},
		{"Chapter 45.cbz", model.FileKindChapterArchive, nil, f(45)},
		{"045.cbz", model.FileKindChapterArchive, nil, f(45)},
		{"Naruto - 045.5.cbz", model.FileKindChapterArchive, nil, f(45.5)},
		{"Dragon Ball Vol.01.cbz", model.FileKindVolumeArchive, f(1), nil},
		{"Dragon Ball - Volume 01.cbz", model.FileKindVolumeArchive, f(1), nil},
		{"Dragon Ball v01.cbz", model.FileKindVolumeArchive, f(1), nil},
		{"Ch.32.5.cbz", model.FileKindChapterArchive, nil, f(32.5)},
		{"Vol.12 Ch.0001.cbz", model.FileKindChapterArchive, f(12), f(1)},
		// A non-keyword "chapter" word (so chRe doesn't fire) combined with
		// a bracketed volume marker must still be read as a chapter, not
		// misclassified as a whole-volume archive that loses the chapter
		// number entirely.
		{"capitulo-57 (v02).cbz", model.FileKindChapterArchive, f(2), f(57)},
		// Comma decimal separator, common in Spanish/European releases -
		// must be distinguished from the plain-integer case, not dropped.
		{"capitulo-1,5.cbz", model.FileKindChapterArchive, nil, f(1.5)},
		{"capitulo-1.cbz", model.FileKindChapterArchive, nil, f(1)},
		{"Ch.32,5.cbz", model.FileKindChapterArchive, nil, f(32.5)},
		// Dash/underscore as a decimal separator - reported real-world case:
		// "capitulo-45.cbz" and "capitulo-45-1.cbz" must resolve to distinct
		// chapter numbers (45 and 45.1), not collide.
		{"capitulo-45.cbz", model.FileKindChapterArchive, nil, f(45)},
		{"capitulo-45-1.cbz", model.FileKindChapterArchive, nil, f(45.1)},
		{"capitulo_45_1.cbz", model.FileKindChapterArchive, nil, f(45.1)},
		{"Ch.32-5.cbz", model.FileKindChapterArchive, nil, f(32.5)},
		// Real-world case: a chapter split into many parts runs past a
		// single digit ("chapter-175-5" through "chapter-175-19" and
		// beyond) - two-digit dash suffixes must resolve correctly too.
		{"chapter-175-9.cbz", model.FileKindChapterArchive, nil, f(175.9)},
		{"chapter-175-10.cbz", model.FileKindChapterArchive, nil, f(175.1)},
		{"chapter-175-19.cbz", model.FileKindChapterArchive, nil, f(175.19)},
		// Three digits is past the cap, so this still falls back to
		// reading just the integer part rather than treating "-123" as a
		// three-digit fraction (which would risk swallowing a date like
		// "2020-05-01" or "series-123-456" wholesale).
		{"capitulo-45-123.cbz", model.FileKindChapterArchive, nil, f(45)},
		{"Thumbs.db", model.FileKindTrash, nil, nil},
		{".DS_Store", model.FileKindTrash, nil, nil},
		{"series.nfo", model.FileKindOther, nil, nil},
	}

	for _, c := range cases {
		pf := ParseFile("/lib/Series/"+c.name, "")
		if pf.Kind != c.wantKind {
			t.Errorf("ParseFile(%q).Kind = %v, want %v", c.name, pf.Kind, c.wantKind)
		}
		if !floatPtrEq(pf.VolumeNum, c.wantVolume) {
			t.Errorf("ParseFile(%q).VolumeNum = %v, want %v", c.name, deref(pf.VolumeNum), deref(c.wantVolume))
		}
		if !floatPtrEq(pf.ChapterNum, c.wantCh) {
			t.Errorf("ParseFile(%q).ChapterNum = %v, want %v", c.name, deref(pf.ChapterNum), deref(c.wantCh))
		}
	}
}

func floatPtrEq(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func TestIsVolumeFolderName(t *testing.T) {
	cases := []struct {
		name string
		want float64
		ok   bool
	}{
		{"Volume 01", 1, true},
		{"volume 12", 12, true},
		{"Volume 032.5", 32.5, true},
		{"Volume1", 1, true},
		{"Vol1", 1, true},
		{"Vol 1", 1, true},
		{"Vol 01", 1, true},
		{"Vol.1", 1, true},
		{"Vol. 1", 1, true},
		{"Vol. 01", 1, true},
		{"V1", 1, true},
		{"V01", 1, true},
		{"v5", 5, true},
		{"Vol.32,5", 32.5, true},
		{"  Vol. 07  ", 7, true},
		{"Chapter 01", 0, false},
		{"Vinland Saga 5", 0, false},
		{"Volume", 0, false},
		{"Volume 01 Extra", 0, false},
		// "-"/"_" are deliberately NOT treated as decimal separators for a
		// whole folder name: "Volume 1-3" reads as an omnibus folder
		// spanning volumes 1 through 3, not "volume 1.3", and misreading it
		// as the latter would be worse than not recognizing it at all.
		{"Volume 1-3", 0, false},
		{"Vol.1-3", 0, false},
	}
	for _, c := range cases {
		got, ok := IsVolumeFolderName(c.name)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("IsVolumeFolderName(%q) = (%v, %v), want (%v, %v)", c.name, got, ok, c.want, c.ok)
		}
	}
}
