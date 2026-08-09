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

// metronBase is a var (not const) so tests can point it at a local
// httptest server instead of the real API.
var metronBase = "https://metron.cloud/api"

const metronUserAgent = "Mangarium/1.0 (+https://github.com/Coolknight/Mangarium)"

// Metron queries the community-run Metron comic database
// (https://metron.cloud/api/), an open, community-maintained REST API for
// Western comics built as an alternative to the corporately-owned Comic
// Vine. Unlike every other provider here, it requires a registered
// account - every request is HTTP Basic Authenticated.
type Metron struct {
	username string
	password string
	client   *http.Client
	limiter  *rateLimiter
}

// NewMetron builds a Metron provider. username/password are a free
// metron.cloud account's credentials, required on every request - Metron
// has no anonymous read tier.
func NewMetron(username, password string, client *http.Client) *Metron {
	// Metron documents 30 requests/minute and 10,000/day for registered
	// accounts.
	return &Metron{username: username, password: password, client: client, limiter: newRateLimiter(30)}
}

func (m *Metron) Name() model.ProviderName { return model.ProviderMetron }

// metronSeriesIDRe matches Metron's plain integer series IDs.
var metronSeriesIDRe = regexp.MustCompile(`^\d+$`)

type metronGenericItem struct {
	Name string `json:"name"`
}

type metronSeriesResponse struct {
	Name        string              `json:"name"`
	YearBegan   int                 `json:"year_began"`
	IssueCount  int                 `json:"issue_count"`
	Desc        string              `json:"desc"`
	Status      string              `json:"status"`
	Publisher   metronGenericItem   `json:"publisher"`
	Genres      []metronGenericItem `json:"genres"`
	ResourceURL string              `json:"resource_url"`
}

func (m *Metron) newRequest(ctx context.Context, u string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(m.username, m.password)
	req.Header.Set("User-Agent", metronUserAgent)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (m *Metron) FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error) {
	id = strings.TrimSpace(id)
	if !metronSeriesIDRe.MatchString(id) {
		return nil, fmt.Errorf("metron: invalid id %q, expected a numeric series id", id)
	}
	if m.username == "" || m.password == "" {
		return nil, fmt.Errorf("metron: no credentials configured (set METRON_USERNAME and METRON_PASSWORD)")
	}
	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	req, err := m.newRequest(ctx, fmt.Sprintf("%s/series/%s/", metronBase, url.PathEscape(id)))
	if err != nil {
		return nil, fmt.Errorf("metron: build request: %w", err)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("metron: request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metron: GET /series/%s: status %d", id, resp.StatusCode)
	}

	var parsed metronSeriesResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("metron: decode response: %w", err)
	}

	genres := make([]string, 0, len(parsed.Genres))
	for _, g := range parsed.Genres {
		genres = append(genres, g.Name)
	}

	return &model.SeriesMetadata{
		Ref:           model.SeriesRef{Provider: model.ProviderMetron, ID: id},
		Title:         parsed.Name,
		TotalChapters: parsed.IssueCount,
		// Like Comic Vine, Metron has no manga-style chapter->volume
		// mapping - its own "volume" field means "which numbered run of
		// this series" (e.g. a 2016 relaunch), not a collected book, so
		// it isn't TotalVolumes and issues stay ungrouped unless their
		// own filename says otherwise.
		Status:    mapMetronStatus(parsed.Status),
		SiteURL:   parsed.ResourceURL,
		Genres:    genres,
		Summary:   parsed.Desc,
		Publisher: parsed.Publisher.Name,
		Year:      parsed.YearBegan,
	}, nil
}

func mapMetronStatus(s string) model.SeriesStatus {
	switch strings.ToLower(s) {
	case "ongoing":
		return model.StatusOngoing
	case "completed", "ended":
		return model.StatusCompleted
	case "cancelled", "canceled":
		return model.StatusCancelled
	case "hiatus":
		return model.StatusHiatus
	default:
		return model.StatusUnknown
	}
}

type metronSeriesListResponse struct {
	Results []struct {
		ID         int    `json:"id"`
		SeriesName string `json:"series"`
		YearBegan  int    `json:"year_began"`
	} `json:"results"`
}

func (m *Metron) Search(ctx context.Context, query string) ([]model.SearchResult, error) {
	if m.username == "" || m.password == "" {
		return nil, fmt.Errorf("metron: no credentials configured (set METRON_USERNAME and METRON_PASSWORD)")
	}
	if err := m.limiter.Wait(ctx); err != nil {
		return nil, err
	}

	req, err := m.newRequest(ctx, fmt.Sprintf("%s/series/?name=%s", metronBase, url.QueryEscape(query)))
	if err != nil {
		return nil, fmt.Errorf("metron: build search request: %w", err)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("metron: search request failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("metron: GET /series: status %d", resp.StatusCode)
	}

	var parsed metronSeriesListResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("metron: decode search response: %w", err)
	}

	// Metron's series list doesn't carry a cover image (only individual
	// issues have one) - search results here render without a thumbnail,
	// same graceful fallback the UI already has for any provider result
	// missing a CoverImageURL.
	results := make([]model.SearchResult, 0, len(parsed.Results))
	for _, item := range parsed.Results {
		results = append(results, model.SearchResult{
			Ref:   model.SeriesRef{Provider: model.ProviderMetron, ID: strconv.Itoa(item.ID)},
			Title: item.SeriesName,
			Year:  item.YearBegan,
		})
	}
	return results, nil
}
