import { useState } from 'react'
import type { FormEvent } from 'react'
import type { ProviderName } from '../types'
import { ApiError } from '../api'

const PROVIDER_HINTS: Record<ProviderName, { label: string; placeholder: string; help: string }> = {
  AniList: { label: 'AniList', placeholder: '30013', help: 'the number in anilist.co/manga/<id>' },
  MangaDex: {
    label: 'MangaDex',
    placeholder: 'a1c7c817-4e59-43b7-9365-09675a149a6f',
    help: 'the UUID in mangadex.org/title/<id>',
  },
  MangaUpdates: {
    label: 'MangaUpdates',
    placeholder: '17360452316',
    help: 'the number in mangaupdates.com/series/<id>',
  },
}

interface Props {
  folderName: string
  onSubmit: (provider: ProviderName, id: string) => Promise<void>
  onDismiss: () => void
}

/**
 * Lets the user tag an untagged library folder with a provider + ID so
 * Mangarium can identify it on the next organize run. Only renames the
 * folder - metadata isn't fetched until organize actually runs.
 */
export function AddTagDialog({ folderName, onSubmit, onDismiss }: Props) {
  const [provider, setProvider] = useState<ProviderName>('AniList')
  const [id, setId] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const hint = PROVIDER_HINTS[provider]

  async function handleSubmit(e: FormEvent) {
    e.preventDefault()
    const trimmed = id.trim()
    if (!trimmed || submitting) return
    setSubmitting(true)
    setError(null)
    try {
      await onSubmit(provider, trimmed)
    } catch (err) {
      setError(err instanceof ApiError ? err.message : String(err))
      setSubmitting(false)
    }
  }

  return (
    <div className="dialog-backdrop" onClick={onDismiss}>
      <form className="dialog card" onClick={(e) => e.stopPropagation()} onSubmit={handleSubmit}>
        <h3>Tag &quot;{folderName}&quot;</h3>
        <p>Tell Mangarium which series this is so it can fetch metadata and a poster when you organize it.</p>

        <label className="field">
          <span>Provider</span>
          <select value={provider} onChange={(e) => setProvider(e.target.value as ProviderName)}>
            {Object.keys(PROVIDER_HINTS).map((p) => (
              <option key={p} value={p}>
                {PROVIDER_HINTS[p as ProviderName].label}
              </option>
            ))}
          </select>
        </label>

        <label className="field">
          <span>ID ({hint.help})</span>
          <input
            value={id}
            onChange={(e) => setId(e.target.value)}
            placeholder={hint.placeholder}
            autoFocus
            spellCheck={false}
          />
        </label>

        {error && <div className="alert alert-error">{error}</div>}

        <div className="dialog-actions">
          <button type="button" className="btn" onClick={onDismiss}>
            Cancel
          </button>
          <button type="submit" className="btn btn-primary" disabled={submitting || !id.trim()}>
            {submitting ? 'Tagging…' : 'Add tag'}
          </button>
        </div>
      </form>
    </div>
  )
}
