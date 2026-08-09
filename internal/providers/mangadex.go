package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Coolknight/Mangarium/internal/model"
)

// mangaDexBase is a var (not const) so tests can point it at a local
// httptest server instead of the real API.
var mangaDexBase = "https://api.mangadex.org"

// mangaDexUserAgent identifies this app to MangaDex, which requires a real
// (non-browser-spoofed) User-Agent on every request.
const mangaDexUserAgent = "Mangarium/1.0 (+https://github.com/Coolknight/Mangarium)"

// MangaDex queries the public MangaDex REST API (https://api.mangadex.org).
// No API key is needed for read-only manga lookups.
type MangaDex struct {
	client  *http.Client
	limiter *rateLimiter
}

// NewMangaDex builds a MangaDex provider, self-throttled to MangaDex's
// documented ~5 req/sec ceiling.
func NewMangaDex(client *http.Client) *MangaDex {
	return &MangaDex{client: client, limiter: newRateLimiter(5 * 60)}
}

func (m *MangaDex) Name() model.ProviderName { return model.ProviderMangaDex }

type mangaDexMangaResponse struct {
	Data struct {
		ID         string `json:"id"`
		Attributes struct {
			Title       map[string]string `json:"title"`
			Description map[string]string `json:"description"`
			Status      string            `json:"status"`
			Year        *int              `json:"year"`
			Tags        []struct {
				Attributes struct {
					Name  map[string]string `json:"name"`
					Group string            `json:"group"`
				} `json:"attributes"`
			} `json:"tags"`
		} `json:"attributes"`
		Relationships []struct {
			Type       string `json:"type"`
			Attributes struct {
				FileName string `json:"fileName"`
			} `json:"attributes"`
		} `json:"relationships"`
	} `json:"data"`
}

// mangaDexAggregateResponse mirrors GET /manga/{id}/aggregate. MangaDex
// doesn't expose a simple "total chapters/volumes" number on the manga
// entity itself, so we derive it from this structure: count of volume keys
// (excluding "none", the bucket for chapters not assigned to a volume) and
// the sum of every volume's chapter-key count.
type mangaDexAggregateResponse struct {
	Volumes map[string]struct {
		Chapters map[string]json.RawMessage `json:"chapters"`
	} `json:"volumes"`
}

func (m *MangaDex) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	id = strings.TrimSpace(id)
	if !looksLikeUUID(id) {
		return nil, fmt.Errorf("mangadex: invalid id %q, expected a UUID", id)
	}

	manga, err := m.fetchManga(ctx, id)
	if err != nil {
		return nil, err
	}
	// Aggregate is best-effort: don't fail the whole lookup just because
	// chapter/volume counts couldn't be derived from it. But don't go
	// silent about it either - record it as a warning so a caller can
	// surface it, instead of quietly organizing with no volume data and
	// no indication why.
	var warnings []string
	totalCh, totalVol, chapterVolumes, aggErr := m.fetchAggregate(ctx, id)
	if aggErr != nil {
		totalCh, totalVol, chapterVolumes = 0, 0, nil
		warnings = append(warnings, fmt.Sprintf("mangadex: could not fetch volume/chapter data (%v); chapters won't be grouped into volumes unless their own filename or folder says so", aggErr))
	}

	title := manga.Data.Attributes.Title["en"]
	if title == "" {
		for _, v := range manga.Data.Attributes.Title {
			title = v
			break
		}
	}

	var cover string
	for _, rel := range manga.Data.Relationships {
		if rel.Type == "cover_art" && rel.Attributes.FileName != "" {
			cover = fmt.Sprintf("https://uploads.mangadex.org/covers/%s/%s", id, rel.Attributes.FileName)
			break
		}
	}

	var genres []string
	for _, t := range manga.Data.Attributes.Tags {
		if t.Attributes.Group == "genre" {
			if name := t.Attributes.Name["en"]; name != "" {
				genres = append(genres, name)
			}
		}
	}

	var year int
	if manga.Data.Attributes.Year != nil {
		year = *manga.Data.Attributes.Year
	}

	return &model.SeriesMetadata{
		Ref:            model.SeriesRef{Provider: model.ProviderMangaDex, ID: id},
		Title:          title,
		TotalChapters:  totalCh,
		TotalVolumes:   totalVol,
		Status:         mapMangaDexStatus(manga.Data.Attributes.Status),
		CoverImageURL:  cover,
		SiteURL:        "https://mangadex.org/title/" + id,
		Genres:         genres,
		Summary:        manga.Data.Attributes.Description["en"],
		Year:           year,
		ChapterVolumes: chapterVolumes,
		Warnings:       warnings,
	}, nil
}

func (m *MangaDex) fetchManga(ctx context.Context, id string) (*mangaDexMangaResponse, error) {
	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/manga/%s?includes[]=cover_art", mangaDexBase, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("mangadex: build request: %w", err)
	}
	req.Header.Set("User-Agent", mangaDexUserAgent)

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mangadex: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mangadex: GET /manga/%s: status %d", id, resp.StatusCode)
	}

	var parsed mangaDexMangaResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("mangadex: decode response: %w", err)
	}
	return &parsed, nil
}

// aggregateRetries is how many times fetchAggregate retries after a
// transient-looking failure (network error, 429, or 5xx) before giving up.
// The aggregate call has intermittently been the one part of a MangaDex
// lookup to fail while the main series lookup succeeds; a couple of quick
// retries turn a one-off blip into a non-issue instead of a silent gap.
const aggregateRetries = 3

// fetchAggregate calls GET /manga/{id}/aggregate and returns the total
// chapter/volume counts plus the chapter->volume mapping itself (chapter
// number string -> volume number string), built directly from the
// response's map keys - the aggregate structure's outer key is the volume
// number, and each volume's "chapters" map is keyed by chapter number, so
// no need to even unmarshal the chapter detail objects.
//
// includeUnavailable=1 is essential: without it, this endpoint silently
// omits any chapter MangaDex has no readable pages for (nobody ever
// uploaded it, or the upload was later pulled) - not flagged, just absent,
// sometimes for an entire volume. That parameter is the same one behind
// MangaDex's own "Show unavailable chapters" checkbox; with it set, those
// chapters come back too, each still carrying its real, authoritative
// volume number.
func (m *MangaDex) fetchAggregate(ctx context.Context, id string) (chapters, volumes int, chapterVolumes map[string]string, err error) {
	for attempt := 1; attempt <= aggregateRetries; attempt++ {
		chapters, volumes, chapterVolumes, err = m.fetchAggregateOnce(ctx, id)
		if err == nil {
			return chapters, volumes, chapterVolumes, nil
		}
		if attempt < aggregateRetries {
			select {
			case <-time.After(time.Duration(attempt) * 500 * time.Millisecond):
			case <-ctx.Done():
				return 0, 0, nil, ctx.Err()
			}
		}
	}
	return 0, 0, nil, fmt.Errorf("after %d attempts: %w", aggregateRetries, err)
}

func (m *MangaDex) fetchAggregateOnce(ctx context.Context, id string) (chapters, volumes int, chapterVolumes map[string]string, err error) {
	if err := m.limiter.Wait(ctx); err != nil {
		return 0, 0, nil, err
	}
	u := fmt.Sprintf("%s/manga/%s/aggregate?includeUnavailable=1", mangaDexBase, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("mangadex: build aggregate request: %w", err)
	}
	req.Header.Set("User-Agent", mangaDexUserAgent)

	resp, err := m.client.Do(req)
	if err != nil {
		return 0, 0, nil, fmt.Errorf("mangadex: aggregate request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, 0, nil, fmt.Errorf("mangadex: GET /manga/%s/aggregate: status %d", id, resp.StatusCode)
	}

	var parsed mangaDexAggregateResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, 0, nil, fmt.Errorf("mangadex: decode aggregate: %w", err)
	}

	chapterVolumes = map[string]string{}
	for volKey, v := range parsed.Volumes {
		chapters += len(v.Chapters)
		if volKey == "none" {
			continue // chapters not assigned to any volume
		}
		volumes++
		for chKey := range v.Chapters {
			chapterVolumes[chKey] = volKey
		}
	}
	return chapters, volumes, chapterVolumes, nil
}

type mangaDexSearchResponse struct {
	Data []struct {
		ID         string `json:"id"`
		Attributes struct {
			Title     map[string]string   `json:"title"`
			AltTitles []map[string]string `json:"altTitles"`
			Status    string              `json:"status"`
			Year      *int                `json:"year"`
		} `json:"attributes"`
		Relationships []struct {
			Type       string `json:"type"`
			Attributes struct {
				FileName string `json:"fileName"`
			} `json:"attributes"`
		} `json:"relationships"`
	} `json:"data"`
}

func (m *MangaDex) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}
	u := fmt.Sprintf("%s/manga?title=%s&limit=12&includes[]=cover_art", mangaDexBase, url.QueryEscape(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("mangadex: build search request: %w", err)
	}
	req.Header.Set("User-Agent", mangaDexUserAgent)

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mangadex: search request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mangadex: GET /manga?title=...: status %d", resp.StatusCode)
	}

	var parsed mangaDexSearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("mangadex: decode search response: %w", err)
	}

	results := make([]model.SearchResult, 0, len(parsed.Data))
	for _, item := range parsed.Data {
		title := item.Attributes.Title["en"]
		if title == "" {
			// The primary title is often in the original language (e.g.
			// "ja-ro" romaji) with the English name only in altTitles -
			// check there before giving up and taking whatever's first.
			for _, alt := range item.Attributes.AltTitles {
				if v := alt["en"]; v != "" {
					title = v
					break
				}
			}
		}
		if title == "" {
			for _, v := range item.Attributes.Title {
				title = v
				break
			}
		}

		var cover string
		for _, rel := range item.Relationships {
			if rel.Type == "cover_art" && rel.Attributes.FileName != "" {
				// .256.jpg requests a pre-sized thumbnail - plenty for a
				// search result card and much lighter than the full cover.
				cover = fmt.Sprintf("https://uploads.mangadex.org/covers/%s/%s.256.jpg", item.ID, rel.Attributes.FileName)
				break
			}
		}

		r := model.SearchResult{
			Ref:           model.SeriesRef{Provider: model.ProviderMangaDex, ID: item.ID},
			Title:         title,
			CoverImageURL: cover,
			Status:        mapMangaDexStatus(item.Attributes.Status),
		}
		if item.Attributes.Year != nil {
			r.Year = *item.Attributes.Year
		}
		results = append(results, r)
	}
	return results, nil
}

func mapMangaDexStatus(s string) model.SeriesStatus {
	switch strings.ToLower(s) {
	case "completed":
		return model.StatusCompleted
	case "ongoing":
		return model.StatusOngoing
	case "hiatus":
		return model.StatusHiatus
	case "cancelled":
		return model.StatusCancelled
	default:
		return model.StatusUnknown
	}
}
