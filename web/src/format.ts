import type { SeriesRef } from './types'

const rtf = new Intl.RelativeTimeFormat('en', { numeric: 'auto' })

/** Formats an ISO timestamp as a short relative time, e.g. "2m ago". */
export function relativeTime(iso: string | undefined): string {
  if (!iso) return ''
  const diffMs = new Date(iso).getTime() - Date.now()
  const diffSec = Math.round(diffMs / 1000)
  const abs = Math.abs(diffSec)

  if (abs < 60) return rtf.format(diffSec, 'second')
  const diffMin = Math.round(diffSec / 60)
  if (Math.abs(diffMin) < 60) return rtf.format(diffMin, 'minute')
  const diffHour = Math.round(diffMin / 60)
  if (Math.abs(diffHour) < 24) return rtf.format(diffHour, 'hour')
  const diffDay = Math.round(diffHour / 24)
  return rtf.format(diffDay, 'day')
}

/** Returns the last path segment, e.g. "/library/Naruto" -> "Naruto". */
export function baseName(path: string | undefined): string {
  if (!path) return ''
  const parts = path.replace(/\/+$/, '').split('/')
  return parts[parts.length - 1] || path
}

/** Builds the series page URL for a folder's provider tag. */
export function providerUrl(ref: SeriesRef): string {
  switch (ref.provider) {
    case 'AniList':
      return `https://anilist.co/manga/${encodeURIComponent(ref.id)}`
    case 'MangaDex':
      return `https://mangadex.org/title/${encodeURIComponent(ref.id)}`
    case 'MangaUpdates':
      return `https://www.mangaupdates.com/series/${encodeURIComponent(ref.id)}`
    case 'ComicVine':
      return `https://comicvine.gamespot.com/volume/${encodeURIComponent(ref.id)}/`
    case 'Metron':
      return `https://metron.cloud/series/${encodeURIComponent(ref.id)}/`
  }
}
