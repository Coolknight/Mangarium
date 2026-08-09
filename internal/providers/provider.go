// Package providers fetches normalized series metadata from external
// catalogs (AniList, MangaDex, MangaUpdates for manga; Comic Vine and
// Metron for Western comics/graphic novels) given the ID parsed out of a
// folder's "{Provider-ID}" tag.
package providers

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Coolknight/Mangarium/internal/model"
)

// Provider fetches metadata for a single series from one external catalog.
type Provider interface {
	Name() model.ProviderName
	// FetchSeries looks up a series by the provider-specific ID (an
	// AniList/MangaUpdates integer or a MangaDex UUID, as a string) and
	// returns normalized metadata.
	FetchSeries(ctx context.Context, id string) (*model.SeriesMetadata, error)
	// Search looks up series by title, for the "search and pick" tagging
	// flow - the user never has to find and copy a raw ID by hand.
	Search(ctx context.Context, query string) ([]model.SearchResult, error)
}

// Registry looks up a Provider by name.
type Registry struct {
	providers map[model.ProviderName]Provider
}

// NewRegistry builds a registry with the providers that need no
// credentials, all sharing one *http.Client (with a sane timeout) and its
// own rate limiter tuned to that provider's documented limits. Comic Vine
// and Metron aren't registered here since both require credentials that
// aren't always configured - see cmd/mangarium, which calls Register
// itself for those two only when their env vars are set.
func NewRegistry(httpClient *http.Client) *Registry {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	r := &Registry{providers: map[model.ProviderName]Provider{}}
	r.Register(NewAniList(httpClient))
	r.Register(NewMangaDex(httpClient))
	r.Register(NewMangaUpdates(httpClient))
	return r
}

func (r *Registry) Register(p Provider) {
	r.providers[p.Name()] = p
}

// Names returns every currently-registered provider, in the same order as
// model.AllProviders. The frontend uses this (via GET /api/config) to only
// offer providers that are actually usable - AniList/MangaDex/MangaUpdates
// always appear here; Comic Vine/Metron only do once configured.
func (r *Registry) Names() []model.ProviderName {
	names := make([]model.ProviderName, 0, len(r.providers))
	for _, name := range model.AllProviders {
		if _, ok := r.providers[name]; ok {
			names = append(names, name)
		}
	}
	return names
}

func (r *Registry) Get(name model.ProviderName) (Provider, error) {
	p, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("providers: unknown provider %q", name)
	}
	return p, nil
}

// Fetch is a convenience wrapper: look up the provider named in ref and
// fetch the series it points to.
func (r *Registry) Fetch(ctx context.Context, ref model.SeriesRef) (*model.SeriesMetadata, error) {
	p, err := r.Get(ref.Provider)
	if err != nil {
		return nil, err
	}
	md, err := p.FetchSeries(ctx, ref.ID)
	if err != nil {
		return nil, fmt.Errorf("providers: %s: %w", ref.Provider, err)
	}
	return md, nil
}

// Search is a convenience wrapper: look up the named provider and search it.
func (r *Registry) Search(ctx context.Context, name model.ProviderName, query string) ([]model.SearchResult, error) {
	p, err := r.Get(name)
	if err != nil {
		return nil, err
	}
	results, err := p.Search(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("providers: %s: %w", name, err)
	}
	return results, nil
}
