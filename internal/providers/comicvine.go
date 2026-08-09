package providers

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Coolknight/Mangarium/internal/model"
)

// comicVineBase is a var (not const) so tests can point it at a local
// httptest server instead of the real API.
var comicVineBase = "https://comicvine.gamespot.com/api"

// comicVineUserAgent identifies this app to Comic Vine, which - like
// MangaDex - expects a real User-Agent on every request.
const comicVineUserAgent = "Mangarium/1.0 (+https://github.com/Coolknight/Mangarium)"

// ComicVine queries the Comic Vine API (https://comicvine.gamespot.com/api/)
// for Western comics/graphic novels. Comic Vine calls a series a "volume"
// in its own terminology - not to be confused with Mangarium's own
// chapter/volume grouping, which Comic Vine's API has no equivalent of
// (see FetchSeries). Requires an API key; there is no anonymous tier.
type ComicVine struct {
	apiKey  string
	client  *http.Client
	limiter *rateLimiter
}

// NewComicVine builds a Comic Vine provider. apiKey is obtained by signing
// in at https://comicvine.gamespot.com/api/.
func NewComicVine(apiKey string, client *http.Client) *ComicVine {
	// Comic Vine documents 200 requests per resource per hour (~1 every
	// 18s) and separately blocks bursts via velocity detection, so this
	// stays well under both rather than trying to use the full hourly
	// allowance in a tight loop.
	return &ComicVine{apiKey: apiKey, client: client, limiter: newRateLimiter(3)}
}

func (c *ComicVine) Name() model.ProviderName { return model.ProviderComicVine }

// comicVineIDRe matches Comic Vine's "4050-1234" style resource IDs
// exactly as they appear in the site's own URLs
// (comicvine.gamespot.com/.../4050-1234/) - the string a user would copy
// straight out of their browser's address bar into a folder tag.
var comicVineIDRe = regexp.MustCompile(`^\d+-\d+$`)

// comicVineResourceIDRe extracts that same "4050-1234" id out of an
// api_detail_url like "https://comicvine.gamespot.com/api/volume/4050-1234/".
// Search results only carry a bare, unprefixed integer "id" field, but
// FetchSeries needs the prefixed form to build a valid /volume/ URL, so
// this is what keeps a tagged ID consistent between Search and FetchSeries.
var comicVineResourceIDRe = regexp.MustCompile(`/(\d+-\d+)/?$`)

type comicVineImage struct {
	OriginalURL string `json:"original_url"`
	MediumURL   string `json:"medium_url"`
}

type comicVineVolumeResponse struct {
	StatusCode int    `json:"status_code"`
	Error      string `json:"error"`
	Results    struct {
		Name          string         `json:"name"`
		Deck          string         `json:"deck"`
		Description   string         `json:"description"`
		StartYear     string         `json:"start_year"`
		CountOfIssues int            `json:"count_of_issues"`
		Image         comicVineImage `json:"image"`
		SiteDetailURL string         `json:"site_detail_url"`
		Publisher     *struct {
			Name string `json:"name"`
		} `json:"publisher"`
	} `json:"results"`
}

func (c *ComicVine) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	id = strings.TrimSpace(id)
	if !comicVineIDRe.MatchString(id) {
		return nil, fmt.Errorf(`comicvine: invalid id %q, expected a volume id like "4050-1234"`, id)
	}
	if c.apiKey == "" {
		return nil, fmt.Errorf("comicvine: no API key configured (set COMICVINE_API_KEY)")
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	u := fmt.Sprintf("%s/volume/%s/?api_key=%s&format=json&field_list=name,deck,description,start_year,count_of_issues,image,site_detail_url,publisher",
		comicVineBase, url.PathEscape(id), url.QueryEscape(c.apiKey))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("comicvine: build request: %w", err)
	}
	req.Header.Set("User-Agent", comicVineUserAgent)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("comicvine: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("comicvine: GET /volume/%s: status %d", id, resp.StatusCode)
	}

	var parsed comicVineVolumeResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("comicvine: decode response: %w", err)
	}
	// status_code 1 is Comic Vine's own "OK" - the HTTP status is 200 even
	// for an invalid API key or an unknown volume id, so this is the only
	// reliable success check.
	if parsed.StatusCode != 1 {
		return nil, fmt.Errorf("comicvine: %s (status_code %d)", parsed.Error, parsed.StatusCode)
	}

	summary := parsed.Results.Description
	if summary == "" {
		summary = parsed.Results.Deck
	}
	summary = stripHTML(summary)

	var publisher string
	if parsed.Results.Publisher != nil {
		publisher = parsed.Results.Publisher.Name
	}

	year, _ := strconv.Atoi(parsed.Results.StartYear)

	cover := parsed.Results.Image.MediumURL
	if cover == "" {
		cover = parsed.Results.Image.OriginalURL
	}

	return &model.SeriesMetadata{
		Ref:           model.SeriesRef{Provider: model.ProviderComicVine, ID: id},
		Title:         parsed.Results.Name,
		TotalChapters: parsed.Results.CountOfIssues,
		// Comic Vine has no equivalent of manga's chapter->volume
		// grouping - an ongoing comic's individual issues are the
		// organize unit (like a chapter) and stay ungrouped at the
		// series root unless their own filename says otherwise. Status
		// is left Unknown for the same reason: Comic Vine doesn't
		// reliably expose an ongoing/completed concept for a volume.
		Status:        model.StatusUnknown,
		CoverImageURL: cover,
		SiteURL:       parsed.Results.SiteDetailURL,
		Summary:       summary,
		Publisher:     publisher,
		Year:          year,
	}, nil
}

type comicVineSearchResponse struct {
	StatusCode int `json:"status_code"`
	Results    []struct {
		APIDetailURL string         `json:"api_detail_url"`
		Name         string         `json:"name"`
		StartYear    string         `json:"start_year"`
		Image        comicVineImage `json:"image"`
	} `json:"results"`
}

func (c *ComicVine) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if c.apiKey == "" {
		return nil, fmt.Errorf("comicvine: no API key configured (set COMICVINE_API_KEY)")
	}
	if err := c.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	u := fmt.Sprintf("%s/search/?api_key=%s&format=json&resources=volume&limit=20&field_list=name,start_year,image,api_detail_url&query=%s",
		comicVineBase, url.QueryEscape(c.apiKey), url.QueryEscape(query))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("comicvine: build search request: %w", err)
	}
	req.Header.Set("User-Agent", comicVineUserAgent)

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("comicvine: search request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("comicvine: GET /search: status %d", resp.StatusCode)
	}

	var parsed comicVineSearchResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("comicvine: decode search response: %w", err)
	}

	results := make([]model.SearchResult, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		m := comicVineResourceIDRe.FindStringSubmatch(item.APIDetailURL)
		if m == nil {
			continue // no usable volume id to tag with - skip rather than guess
		}
		year, _ := strconv.Atoi(item.StartYear)
		cover := item.Image.MediumURL
		if cover == "" {
			cover = item.Image.OriginalURL
		}
		results = append(results, model.SearchResult{
			Ref:           model.SeriesRef{Provider: model.ProviderComicVine, ID: m[1]},
			Title:         item.Name,
			CoverImageURL: cover,
			Year:          year,
		})
	}
	return results, nil
}
