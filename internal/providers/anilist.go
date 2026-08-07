package providers

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/Coolknight/Mangarium/internal/model"
)

// aniListEndpoint is a var (not const) so tests can point it at a local
// httptest server instead of the real API.
var aniListEndpoint = "https://graphql.anilist.co"

const aniListQuery = `query ($id: Int) {
  Media(id: $id, type: MANGA) {
    id
    title { romaji english native }
    chapters
    volumes
    status
    description(asHtml: false)
    genres
    startDate { year }
    coverImage { extraLarge large }
    siteUrl
  }
}`

const aniListSearchQuery = `query ($search: String) {
  Page(page: 1, perPage: 10) {
    media(search: $search, type: MANGA) {
      id
      title { romaji english native }
      coverImage { medium }
      status
      startDate { year }
    }
  }
}`

// AniList queries the public AniList GraphQL API (https://graphql.anilist.co).
// No API key is needed for read-only Media queries.
type AniList struct {
	client  *http.Client
	limiter *rateLimiter
}

// NewAniList builds an AniList provider. AniList's documented limit is 90
// req/min, but it has been running in a degraded 30 req/min state — the
// limiter uses the conservative figure so callers don't have to think
// about it.
func NewAniList(client *http.Client) *AniList {
	return &AniList{client: client, limiter: newRateLimiter(30)}
}

func (a *AniList) Name() model.ProviderName { return model.ProviderAniList }

type aniListResponse struct {
	Data struct {
		Media *struct {
			ID    int `json:"id"`
			Title struct {
				Romaji  string `json:"romaji"`
				English string `json:"english"`
				Native  string `json:"native"`
			} `json:"title"`
			Chapters    *int     `json:"chapters"`
			Volumes     *int     `json:"volumes"`
			Status      string   `json:"status"`
			Description string   `json:"description"`
			Genres      []string `json:"genres"`
			StartDate   struct {
				Year *int `json:"year"`
			} `json:"startDate"`
			CoverImage struct {
				ExtraLarge string `json:"extraLarge"`
				Large      string `json:"large"`
			} `json:"coverImage"`
			SiteURL string `json:"siteUrl"`
		} `json:"Media"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (a *AniList) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	idInt, err := strconv.Atoi(strings.TrimSpace(id))
	if err != nil {
		return nil, fmt.Errorf("anilist: invalid id %q, expected an integer: %w", id, err)
	}

	if err := a.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{
		"query":     aniListQuery,
		"variables": map[string]any{"id": idInt},
	})
	if err != nil {
		return nil, fmt.Errorf("anilist: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, aniListEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("anilist: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anilist: request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusTooManyRequests {
		return nil, fmt.Errorf("anilist: rate limited (429), retry-after=%s", resp.Header.Get("Retry-After"))
	}

	var parsed aniListResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("anilist: decode response: %w", err)
	}
	if len(parsed.Errors) > 0 {
		return nil, fmt.Errorf("anilist: api error: %s", parsed.Errors[0].Message)
	}
	if parsed.Data.Media == nil {
		return nil, fmt.Errorf("anilist: no manga found for id %d", idInt)
	}
	m := parsed.Data.Media

	title := m.Title.English
	if title == "" {
		title = m.Title.Romaji
	}
	if title == "" {
		title = m.Title.Native
	}

	var alt []string
	for _, t := range []string{m.Title.Romaji, m.Title.English, m.Title.Native} {
		if t != "" && t != title {
			alt = append(alt, t)
		}
	}

	cover := m.CoverImage.ExtraLarge
	if cover == "" {
		cover = m.CoverImage.Large
	}

	md := &model.SeriesMetadata{
		Ref:             model.SeriesRef{Provider: model.ProviderAniList, ID: id},
		Title:           title,
		AlternateTitles: alt,
		Status:          mapAniListStatus(m.Status),
		CoverImageURL:   cover,
		SiteURL:         m.SiteURL,
		Genres:          m.Genres,
		Summary:         stripHTML(m.Description),
	}
	// AniList only reports total chapters/volumes once a series is marked
	// FINISHED; for ongoing series these come back null and the caller
	// should fall back to counting files actually found on disk.
	if m.Chapters != nil {
		md.TotalChapters = *m.Chapters
	}
	if m.Volumes != nil {
		md.TotalVolumes = *m.Volumes
	}
	if m.StartDate.Year != nil {
		md.Year = *m.StartDate.Year
	}
	return md, nil
}

type aniListSearchResponse struct {
	Data struct {
		Page struct {
			Media []struct {
				ID    int `json:"id"`
				Title struct {
					Romaji  string `json:"romaji"`
					English string `json:"english"`
					Native  string `json:"native"`
				} `json:"title"`
				CoverImage struct {
					Medium string `json:"medium"`
				} `json:"coverImage"`
				Status    string `json:"status"`
				StartDate struct {
					Year *int `json:"year"`
				} `json:"startDate"`
			} `json:"media"`
		} `json:"Page"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

func (a *AniList) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if err := a.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	body, err := json.Marshal(map[string]any{
		"query":     aniListSearchQuery,
		"variables": map[string]any{"search": query},
	})
	if err != nil {
		return nil, fmt.Errorf("anilist: marshal request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, aniListEndpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("anilist: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := a.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("anilist: request failed: %w", err)
	}
	defer resp.Body.Close()

	var parsed aniListSearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("anilist: decode response: %w", err)
	}
	if len(parsed.Errors) > 0 {
		return nil, fmt.Errorf("anilist: api error: %s", parsed.Errors[0].Message)
	}

	results := make([]model.SearchResult, 0, len(parsed.Data.Page.Media))
	for _, m := range parsed.Data.Page.Media {
		title := m.Title.English
		if title == "" {
			title = m.Title.Romaji
		}
		if title == "" {
			title = m.Title.Native
		}
		r := model.SearchResult{
			Ref:           model.SeriesRef{Provider: model.ProviderAniList, ID: strconv.Itoa(m.ID)},
			Title:         title,
			CoverImageURL: m.CoverImage.Medium,
			Status:        mapAniListStatus(m.Status),
		}
		if m.StartDate.Year != nil {
			r.Year = *m.StartDate.Year
		}
		results = append(results, r)
	}
	return results, nil
}

func mapAniListStatus(s string) model.SeriesStatus {
	switch strings.ToUpper(s) {
	case "FINISHED":
		return model.StatusCompleted
	case "RELEASING":
		return model.StatusOngoing
	case "HIATUS":
		return model.StatusHiatus
	case "CANCELLED":
		return model.StatusCancelled
	default:
		return model.StatusUnknown
	}
}
