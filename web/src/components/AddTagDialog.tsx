import { useEffect, useState } from 'react'
import type { FormEvent } from 'react'
import type { ProviderName, SearchResult } from '../types'
import { ApiError, getConfig, searchProvider } from '../api'

const PROVIDER_LABELS: Record<ProviderName, string> = {
  AniList: 'AniList',
  MangaDex: 'MangaDex',
  MangaUpdates: 'MangaUpdates',
  ComicVine: 'Comic Vine',
  Metron: 'Metron',
}

// Comic Vine and Metron both need credentials configured server-side
// (COMICVINE_API_KEY, METRON_USERNAME/METRON_PASSWORD) - default to the
// three that always work until /api/config says otherwise, so the
// dropdown never offers a provider that's guaranteed to fail.
const ALWAYS_AVAILABLE: ProviderName[] = ['AniList', 'MangaDex', 'MangaUpdates']

interface Props {
  folderName: string
  onSubmit: (provider: ProviderName, id: string) => Promise<void>
  onDismiss: () => void
}

/** Strips bracketed/parenthesized tags ("[Group]", "(2020)") out of a raw
 * folder name so the default search query reads like a plain title. */
function defaultQuery(folderName: string): string {
  return folderName
    .replace(/\[[^\]]*\]|\([^)]*\)/g, ' ')
    .replace(/\s+/g, ' ')
    .trim()
}

/**
 * Lets the user tag an untagged library folder by searching a provider for
 * the series (defaulting to the folder's own name) and picking a result,
 * instead of having to go find and copy a raw ID by hand. Only renames the
 * folder - metadata isn't fetched until organize actually runs.
 */
export function AddTagDialog({ folderName, onSubmit, onDismiss }: Props) {
  const [provider, setProvider] = useState<ProviderName>('MangaDex')
  const [availableProviders, setAvailableProviders] = useState<ProviderName[]>(ALWAYS_AVAILABLE)
  const [query, setQuery] = useState(() => defaultQuery(folderName))
  const [results, setResults] = useState<SearchResult[] | null>(null)
  const [searching, setSearching] = useState(false)
  const [searchError, setSearchError] = useState<string | null>(null)
  const [taggingID, setTaggingID] = useState<string | null>(null)
  const [tagError, setTagError] = useState<string | null>(null)

  useEffect(() => {
    getConfig()
      .then((c) => setAvailableProviders(c.providers))
      .catch(() => { })
  }, [])

  async function runSearch(p: ProviderName, q: string) {
    const trimmed = q.trim()
    if (!trimmed) {
      setResults([])
      return
    }
    setSearching(true)
    setSearchError(null)
    try {
      const { results } = await searchProvider(p, trimmed)
      setResults(results)
    } catch (err) {
      setSearchError(err instanceof ApiError ? err.message : String(err))
      setResults([])
    } finally {
      setSearching(false)
    }
  }

  // Search once automatically on open, using the folder's own name - the
  // common case needs zero typing.
  useEffect(() => {
    runSearch(provider, query)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  function handleProviderChange(p: ProviderName) {
    setProvider(p)
    runSearch(p, query)
  }

  function handleSearchSubmit(e: FormEvent) {
    e.preventDefault()
    runSearch(provider, query)
  }

  async function handlePick(result: SearchResult) {
    setTaggingID(result.ref.id)
    setTagError(null)
    try {
      await onSubmit(result.ref.provider, result.ref.id)
    } catch (err) {
      setTagError(err instanceof ApiError ? err.message : String(err))
      setTaggingID(null)
    }
  }

  return (
    <div className="dialog-backdrop" onClick={onDismiss}>
      <div className="dialog dialog-search card" onClick={(e) => e.stopPropagation()}>
        <h3>Tag &quot;{folderName}&quot;</h3>
        <p>Search for the series so Mangarium can identify it - pick the right result below to tag the folder.</p>

        <form className="search-bar" onSubmit={handleSearchSubmit}>
          <select value={provider} onChange={(e) => handleProviderChange(e.target.value as ProviderName)}>
            {availableProviders.map((p) => (
              <option key={p} value={p}>
                {PROVIDER_LABELS[p]}
              </option>
            ))}
          </select>
          <input
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Series title…"
            autoFocus
            spellCheck={false}
          />
          <button type="submit" className="btn btn-sm" disabled={searching || !query.trim()}>
            {searching ? 'Searching…' : 'Search'}
          </button>
        </form>

        {searchError && <div className="alert alert-error">{searchError}</div>}
        {tagError && <div className="alert alert-error">{tagError}</div>}

        <div className="search-results">
          {searching && <div className="empty-state">Searching…</div>}
          {!searching && results !== null && results.length === 0 && !searchError && (
            <div className="empty-state">No results. Try different search terms above.</div>
          )}
          {!searching &&
            results?.map((r) => (
              <button
                key={`${r.ref.provider}-${r.ref.id}`}
                type="button"
                className="search-result-row"
                disabled={taggingID !== null}
                onClick={() => handlePick(r)}
              >
                {r.coverImageUrl ? (
                  // referrerPolicy is required here: MangaDex's cover CDN
                  // hotlink-blocks any request carrying a Referer header
                  // from outside mangadex.org by silently swapping in a
                  // generic "read this at MangaDex" placeholder image -
                  // browsers send that header automatically for <img>
                  // tags (curl/Go's http.Client don't), which is why every
                  // result looked like the same picture. Suppressing the
                  // referrer entirely gets the real cover back.
                  <img
                    src={r.coverImageUrl}
                    alt=""
                    className="search-result-cover"
                    referrerPolicy="no-referrer"
                  />
                ) : (
                  <div className="search-result-cover search-result-cover-placeholder">📖</div>
                )}
                <div className="search-result-info">
                  <span className="search-result-title">{r.title}</span>
                  <span className="search-result-meta">
                    {[r.year, r.status].filter(Boolean).join(' · ') || ' '}
                  </span>
                </div>
                <span className="search-result-id">{taggingID === r.ref.id ? 'Tagging…' : `#${r.ref.id}`}</span>
              </button>
            ))}
        </div>

        <div className="dialog-actions">
          <button type="button" className="btn" onClick={onDismiss}>
            Cancel
          </button>
        </div>
      </div>
    </div>
  )
}
