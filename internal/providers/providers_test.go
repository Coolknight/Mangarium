package providers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Coolknight/Mangarium/internal/model"
)

func TestAniListSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Variables struct {
				Search string `json:"search"`
			} `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Variables.Search != "Wistoria" {
			t.Errorf("expected search=Wistoria, got %q", body.Variables.Search)
		}
		w.Write([]byte(`{"data":{"Page":{"media":[
			{"id":125116,"title":{"romaji":"Tsue to Tsurugi no Wistoria","english":"Wistoria: Wand and Sword"},"coverImage":{"medium":"https://example.com/small.jpg"},"status":"RELEASING","startDate":{"year":2020}},
			{"id":179357,"title":{"romaji":"Wistoria Grim Actor","english":null},"coverImage":{"medium":""},"status":"RELEASING","startDate":{"year":2024}}
		]}}}`))
	}))
	defer srv.Close()

	old := aniListEndpoint
	aniListEndpoint = srv.URL
	defer func() { aniListEndpoint = old }()

	p := NewAniList(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	results, err := p.Search(context.Background(), "Wistoria")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("got %d results, want 2", len(results))
	}
	if results[0].Title != "Wistoria: Wand and Sword" || results[0].Ref.ID != "125116" {
		t.Errorf("results[0] = %+v", results[0])
	}
	if results[1].Title != "Wistoria Grim Actor" {
		t.Errorf("results[1] title = %q, want fallback to romaji when english is null", results[1].Title)
	}
}

func TestAniListFetchSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Variables struct {
				ID int `json:"id"`
			} `json:"variables"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Variables.ID != 223 {
			t.Errorf("expected id 223, got %d", body.Variables.ID)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"data":{"Media":{
			"id":223,
			"title":{"romaji":"Dragon Ball","english":"Dragon Ball","native":"ドラゴンボール"},
			"chapters":519,
			"volumes":42,
			"status":"FINISHED",
			"description":"A <b>classic</b> manga.",
			"genres":["Action","Adventure"],
			"startDate":{"year":1984},
			"coverImage":{"extraLarge":"https://example.com/cover.jpg","large":"https://example.com/cover-large.jpg"},
			"siteUrl":"https://anilist.co/manga/223"
		}}}`))
	}))
	defer srv.Close()

	old := aniListEndpoint
	aniListEndpoint = srv.URL
	defer func() { aniListEndpoint = old }()

	p := NewAniList(srv.Client())
	p.limiter = newRateLimiter(1_000_000) // don't slow the test down

	md, err := p.FetchSeries(context.Background(), "223")
	if err != nil {
		t.Fatalf("FetchSeries: %v", err)
	}
	if md.Title != "Dragon Ball" {
		t.Errorf("Title = %q, want Dragon Ball", md.Title)
	}
	if md.TotalChapters != 519 || md.TotalVolumes != 42 {
		t.Errorf("TotalChapters/TotalVolumes = %d/%d, want 519/42", md.TotalChapters, md.TotalVolumes)
	}
	if md.Status != model.StatusCompleted {
		t.Errorf("Status = %q, want completed", md.Status)
	}
	if md.CoverImageURL != "https://example.com/cover.jpg" {
		t.Errorf("CoverImageURL = %q", md.CoverImageURL)
	}
	if md.Summary != "A classic manga." {
		t.Errorf("Summary = %q, want stripped HTML", md.Summary)
	}
	if md.Year != 1984 {
		t.Errorf("Year = %d, want 1984", md.Year)
	}
}

func TestMangaDexFetchSeries(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/manga/a1c7c817-4e59-43b7-9365-09675a149a6f", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") == "" {
			t.Error("expected a User-Agent header on MangaDex requests")
		}
		w.Write([]byte(`{"data":{
			"id":"a1c7c817-4e59-43b7-9365-09675a149a6f",
			"attributes":{
				"title":{"en":"One Piece"},
				"description":{"en":"Pirates."},
				"status":"ongoing",
				"year":1997,
				"tags":[{"attributes":{"name":{"en":"Action"},"group":"genre"}}]
			},
			"relationships":[
				{"id":"cover-1","type":"cover_art","attributes":{"fileName":"cover.png"}}
			]
		}}`))
	})
	mux.HandleFunc("/manga/a1c7c817-4e59-43b7-9365-09675a149a6f/aggregate", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("includeUnavailable") != "1" {
			t.Error("expected includeUnavailable=1 on the aggregate request, so chapters MangaDex has no pages for still contribute their volume number")
		}
		// Chapter 4 is flagged isUnavailable and should still land in
		// ChapterVolumes - that's the whole point of includeUnavailable=1.
		w.Write([]byte(`{"volumes":{
			"1":{"chapters":{"1":{},"2":{},"4":{"isUnavailable":true}}},
			"2":{"chapters":{"3":{}}},
			"none":{"chapters":{"1000":{}}}
		}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	old := mangaDexBase
	mangaDexBase = srv.URL
	defer func() { mangaDexBase = old }()

	p := NewMangaDex(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	md, err := p.FetchSeries(context.Background(), "a1c7c817-4e59-43b7-9365-09675a149a6f")
	if err != nil {
		t.Fatalf("FetchSeries: %v", err)
	}
	if md.Title != "One Piece" {
		t.Errorf("Title = %q, want One Piece", md.Title)
	}
	if md.TotalVolumes != 2 {
		t.Errorf("TotalVolumes = %d, want 2 (excluding 'none' bucket)", md.TotalVolumes)
	}
	if md.TotalChapters != 5 {
		t.Errorf("TotalChapters = %d, want 5 (3+1+1 across all buckets)", md.TotalChapters)
	}
	wantCover := "https://uploads.mangadex.org/covers/a1c7c817-4e59-43b7-9365-09675a149a6f/cover.png"
	if md.CoverImageURL != wantCover {
		t.Errorf("CoverImageURL = %q, want %q", md.CoverImageURL, wantCover)
	}
	if md.Status != model.StatusOngoing {
		t.Errorf("Status = %q, want ongoing", md.Status)
	}

	wantChapterVolumes := map[string]string{"1": "1", "2": "1", "3": "2", "4": "1"}
	if len(md.ChapterVolumes) != len(wantChapterVolumes) {
		t.Fatalf("ChapterVolumes = %+v, want %+v", md.ChapterVolumes, wantChapterVolumes)
	}
	for ch, wantVol := range wantChapterVolumes {
		if got := md.ChapterVolumes[ch]; got != wantVol {
			t.Errorf("ChapterVolumes[%q] = %q, want %q", ch, got, wantVol)
		}
	}
	if _, ok := md.ChapterVolumes["1000"]; ok {
		t.Error("chapter 1000 is in the 'none' bucket and should not appear in ChapterVolumes")
	}
}

func TestMangaDexFetchSeriesSurvivesAggregateFailure(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/manga/a1c7c817-4e59-43b7-9365-09675a149a6f", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"id":"a1c7c817-4e59-43b7-9365-09675a149a6f","attributes":{"title":{"en":"One Piece"},"status":"ongoing"}}}`))
	})
	// Simulates a transient failure on MangaDex's separate aggregate
	// endpoint - the exact scenario that was silently producing metadata
	// with no chapter/volume mapping and no indication why.
	mux.HandleFunc("/manga/a1c7c817-4e59-43b7-9365-09675a149a6f/aggregate", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	old := mangaDexBase
	mangaDexBase = srv.URL
	defer func() { mangaDexBase = old }()

	p := NewMangaDex(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	md, err := p.FetchSeries(context.Background(), "a1c7c817-4e59-43b7-9365-09675a149a6f")
	if err != nil {
		t.Fatalf("FetchSeries should still succeed when only the aggregate call fails: %v", err)
	}
	if md.Title != "One Piece" {
		t.Errorf("Title = %q, want One Piece (from the main lookup, unaffected by the aggregate failure)", md.Title)
	}
	if md.ChapterVolumes != nil {
		t.Errorf("ChapterVolumes = %+v, want nil since the aggregate call failed", md.ChapterVolumes)
	}
	if len(md.Warnings) == 0 {
		t.Error("expected a warning recorded about the failed aggregate call, got none - this failure must not be silent")
	}
}

func TestMangaDexSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("title"); got != "Wistoria" {
			t.Errorf("expected title=Wistoria query param, got %q", got)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("expected a User-Agent header on MangaDex search requests")
		}
		w.Write([]byte(`{"data":[
			{
				"id":"e43a7f5b-6ae7-478d-a4d5-53c8dc3ce52f",
				"attributes":{"title":{"ja-ro":"Tsue to Tsurugi no Wistoria"},"altTitles":[{"en":"Wistoria: Wand and Sword"}],"status":"ongoing","year":2020},
				"relationships":[{"id":"c1","type":"cover_art","attributes":{"fileName":"cover.png"}}]
			}
		]}`))
	}))
	defer srv.Close()

	old := mangaDexBase
	mangaDexBase = srv.URL
	defer func() { mangaDexBase = old }()

	p := NewMangaDex(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	results, err := p.Search(context.Background(), "Wistoria")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if results[0].Title != "Wistoria: Wand and Sword" {
		t.Errorf("Title = %q, want the altTitles English fallback", results[0].Title)
	}
	wantCover := "https://uploads.mangadex.org/covers/e43a7f5b-6ae7-478d-a4d5-53c8dc3ce52f/cover.png.256.jpg"
	if results[0].CoverImageURL != wantCover {
		t.Errorf("CoverImageURL = %q, want %q", results[0].CoverImageURL, wantCover)
	}
	if results[0].Ref.Provider != model.ProviderMangaDex || results[0].Ref.ID != "e43a7f5b-6ae7-478d-a4d5-53c8dc3ce52f" {
		t.Errorf("Ref = %+v", results[0].Ref)
	}
}

func TestMangaDexRejectsNonUUID(t *testing.T) {
	p := NewMangaDex(http.DefaultClient)
	if _, err := p.FetchSeries(context.Background(), "12345"); err == nil {
		t.Error("expected error for non-UUID MangaDex id")
	}
}

func TestMangaUpdatesFetchSeries(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/series/17360452316") {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		w.Write([]byte(`{
			"series_id":17360452316,
			"title":"Naruto",
			"associated":[{"title":"NARUTO -ナルト-"}],
			"description":"Ninjas.",
			"year":"1999",
			"status":"72 volumes (Complete)",
			"completed":true,
			"latest_chapter":700,
			"genres":[{"genre":"Action"}],
			"image":{"url":{"original":"https://example.com/naruto.jpg"}}
		}`))
	}))
	defer srv.Close()

	old := mangaUpdatesBase
	mangaUpdatesBase = srv.URL
	defer func() { mangaUpdatesBase = old }()

	p := NewMangaUpdates(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	md, err := p.FetchSeries(context.Background(), "17360452316")
	if err != nil {
		t.Fatalf("FetchSeries: %v", err)
	}
	if md.Title != "Naruto" {
		t.Errorf("Title = %q, want Naruto", md.Title)
	}
	if md.TotalVolumes != 72 {
		t.Errorf("TotalVolumes = %d, want 72 parsed from status text", md.TotalVolumes)
	}
	if md.TotalChapters != 700 {
		t.Errorf("TotalChapters = %d, want 700", md.TotalChapters)
	}
	if md.Status != model.StatusCompleted {
		t.Errorf("Status = %q, want completed", md.Status)
	}
	if md.Year != 1999 {
		t.Errorf("Year = %d, want 1999", md.Year)
	}
}

func TestMangaUpdatesSearch(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("expected POST, got %s", r.Method)
		}
		var body struct {
			Search string `json:"search"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Search != "Wistoria" {
			t.Errorf("expected search=Wistoria in body, got %q", body.Search)
		}
		w.Write([]byte(`{"total_hits":1,"page":1,"per_page":12,"results":[
			{"record":{"series_id":32295189380,"title":"Tsue to Tsurugi no Wistoria","year":"2020","image":{"url":{"thumb":"https://example.com/thumb.jpg"}}}}
		]}`))
	}))
	defer srv.Close()

	old := mangaUpdatesBase
	mangaUpdatesBase = srv.URL
	defer func() { mangaUpdatesBase = old }()

	p := NewMangaUpdates(srv.Client())
	p.limiter = newRateLimiter(1_000_000)

	results, err := p.Search(context.Background(), "Wistoria")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("got %d results, want 1", len(results))
	}
	if results[0].Ref.ID != "32295189380" || results[0].Title != "Tsue to Tsurugi no Wistoria" || results[0].Year != 2020 {
		t.Errorf("results[0] = %+v", results[0])
	}
}

func TestResolveMangaUpdatesID(t *testing.T) {
	if n, err := resolveMangaUpdatesID("17360452316"); err != nil || n != 17360452316 {
		t.Errorf("resolveMangaUpdatesID(numeric) = %d, %v", n, err)
	}
	if _, err := resolveMangaUpdatesID("ttaew4a"); err != nil {
		t.Errorf("resolveMangaUpdatesID(slug) should decode base36, got err: %v", err)
	}
}

func TestRegistryFetch(t *testing.T) {
	r := NewRegistry(nil)
	if _, err := r.Get(model.ProviderAniList); err != nil {
		t.Errorf("expected AniList to be registered: %v", err)
	}
	if _, err := r.Get("NotAProvider"); err == nil {
		t.Error("expected error for unknown provider")
	}
}
