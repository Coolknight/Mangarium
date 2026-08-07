package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/Coolknight/Mangarium/internal/model"
)

// mangaUpdatesBase is a var (not const) so tests can point it at a local
// httptest server instead of the real API.
var mangaUpdatesBase = "https://api.mangaupdates.com/v1"

// MangaUpdates queries the public MangaUpdates API
// (https://api.mangaupdates.com/v1). No account or API key is needed for
// read-only series lookups.
type MangaUpdates struct {
	client  *http.Client
	limiter *rateLimiter
}

// NewMangaUpdates builds a MangaUpdates provider. MangaUpdates documents no
// hard rate limit for reads, but asks integrations to space requests out
// and cache results, so this self-throttles anyway.
func NewMangaUpdates(client *http.Client) *MangaUpdates {
	return &MangaUpdates{client: client, limiter: newRateLimiter(60)}
}

func (m *MangaUpdates) Name() model.ProviderName { return model.ProviderMangaUpdates }

type mangaUpdatesSeries struct {
	SeriesID   int64  `json:"series_id"`
	Title      string `json:"title"`
	Associated []struct {
		Title string `json:"title"`
	} `json:"associated"`
	Description   string `json:"description"`
	Year          string `json:"year"`
	Status        string `json:"status"` // free text, e.g. "72 volumes (Complete)"
	Completed     bool   `json:"completed"`
	LatestChapter int    `json:"latest_chapter"`
	Genres        []struct {
		Genre string `json:"genre"`
	} `json:"genres"`
	Image struct {
		URL struct {
			Original string `json:"original"`
		} `json:"url"`
	} `json:"image"`
}

// volumesInStatusRe pulls a volume count out of MangaUpdates' free-text
// status field, e.g. "72 volumes (Complete)" -> 72. There is no dedicated
// numeric volumes field in the API response.
var volumesInStatusRe = regexp.MustCompile(`(\d+)\s*volumes?`)

func (m *MangaUpdates) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	numericID, err := resolveMangaUpdatesID(id)
	if err != nil {
		return nil, err
	}

	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	u := fmt.Sprintf("%s/series/%d", mangaUpdatesBase, numericID)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("mangaupdates: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mangaupdates: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mangaupdates: GET /series/%d: status %d", numericID, resp.StatusCode)
	}

	var s mangaUpdatesSeries
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return nil, fmt.Errorf("mangaupdates: decode response: %w", err)
	}

	var alt []string
	for _, a := range s.Associated {
		if a.Title != "" {
			alt = append(alt, a.Title)
		}
	}
	var genres []string
	for _, g := range s.Genres {
		if g.Genre != "" {
			genres = append(genres, g.Genre)
		}
	}

	status := model.StatusOngoing
	if s.Completed {
		status = model.StatusCompleted
	}

	var totalVolumes int
	if match := volumesInStatusRe.FindStringSubmatch(s.Status); match != nil {
		totalVolumes, _ = strconv.Atoi(match[1])
	}

	year, _ := strconv.Atoi(strings.TrimSpace(s.Year))

	return &model.SeriesMetadata{
		Ref:             model.SeriesRef{Provider: model.ProviderMangaUpdates, ID: id},
		Title:           s.Title,
		AlternateTitles: alt,
		TotalChapters:   s.LatestChapter,
		TotalVolumes:    totalVolumes,
		Status:          status,
		CoverImageURL:   s.Image.URL.Original,
		SiteURL:         fmt.Sprintf("https://www.mangaupdates.com/series/%d", numericID),
		Genres:          genres,
		Summary:         s.Description,
		Year:            year,
	}, nil
}

type mangaUpdatesSearchResponse struct {
	Results []struct {
		Record struct {
			SeriesID int64  `json:"series_id"`
			Title    string `json:"title"`
			Year     string `json:"year"`
			Image    struct {
				URL struct {
					Thumb string `json:"thumb"`
				} `json:"url"`
			} `json:"image"`
		} `json:"record"`
	} `json:"results"`
}

func (m *MangaUpdates) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{"search": query, "perpage": 12})
	if err != nil {
		return nil, fmt.Errorf("mangaupdates: marshal search request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, mangaUpdatesBase+"/series/search", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("mangaupdates: build search request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("mangaupdates: search request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("mangaupdates: POST /series/search: status %d", resp.StatusCode)
	}

	var parsed mangaUpdatesSearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("mangaupdates: decode search response: %w", err)
	}

	results := make([]model.SearchResult, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		year, _ := strconv.Atoi(strings.TrimSpace(item.Record.Year))
		results = append(results, model.SearchResult{
			Ref:           model.SeriesRef{Provider: model.ProviderMangaUpdates, ID: strconv.FormatInt(item.Record.SeriesID, 10)},
			Title:         item.Record.Title,
			CoverImageURL: item.Record.Image.URL.Thumb,
			Year:          year,
		})
	}
	return results, nil
}

// resolveMangaUpdatesID accepts either the plain numeric series_id the API
// uses, or the base36 slug MangaUpdates shows in its own URLs nowadays
// (e.g. "ttaew4a"), so users can paste either into a folder tag.
func resolveMangaUpdatesID(id string) (int64, error) {
	id = strings.TrimSpace(id)
	if n, err := strconv.ParseInt(id, 10, 64); err == nil {
		return n, nil
	}
	if n, err := strconv.ParseInt(strings.ToLower(id), 36, 64); err == nil {
		return n, nil
	}
	return 0, fmt.Errorf("mangaupdates: invalid id %q, expected a numeric series_id or base36 slug", id)
}
