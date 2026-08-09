// Mirrors the JSON shapes served by the Go backend (see internal/model and
// internal/scanner). Keep these in sync with the Go structs by hand — this
// project doesn't generate types from Go, since the surface is small.

export type ProviderName = 'AniList' | 'MangaDex' | 'MangaUpdates' | 'ComicVine' | 'Metron'

export interface SeriesRef {
  provider: ProviderName
  id: string
}

export interface DirEntry {
  name: string
  path: string
  isDir: boolean
  ref?: SeriesRef
  isTagged: boolean
  isOrganized: boolean
}

export interface BrowseResponse {
  path: string
  parent: string
  root: string
  entries: DirEntry[]
}

export interface SearchResult {
  ref: SeriesRef
  title: string
  coverImageUrl?: string
  year?: number
  status?: string
}

export type TaskStatus =
  | 'pending'
  | 'running'
  | 'cancelling'
  | 'cancelled'
  | 'completed'
  | 'completed_with_warnings'
  | 'failed'

export interface Task {
  id: string
  folderPath: string
  seriesTitle?: string
  status: TaskStatus
  error?: string
  totalFiles: number
  processedFiles: number
  currentFile?: string
  createdAt: string
  startedAt?: string
  finishedAt?: string
}

export type LogKind = 'info' | 'file' | 'warning' | 'error'

export interface TaskLogEntry {
  id: number
  taskId: string
  timestamp: string
  kind: LogKind
  message: string
  file?: string
}
