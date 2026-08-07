import type { BrowseResponse, ProviderName, SearchResult, SeriesRef, Task, TaskLogEntry } from './types'

class ApiError extends Error {
  status: number

  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  })
  if (!res.ok) {
    let message = res.statusText
    try {
      const body = await res.json()
      if (body?.error) message = body.error
    } catch {
      // response wasn't JSON; fall back to statusText
    }
    throw new ApiError(message, res.status)
  }
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

export function browse(path: string): Promise<BrowseResponse> {
  const qs = path ? `?path=${encodeURIComponent(path)}` : ''
  return request(`/api/browse${qs}`)
}

export function getConfig(): Promise<{ libraryRoot: string; version: string }> {
  return request('/api/config')
}

export function listTasks(): Promise<{ tasks: Task[] }> {
  return request('/api/tasks')
}

export function getTask(id: string): Promise<Task> {
  return request(`/api/tasks/${encodeURIComponent(id)}`)
}

export function getTaskLogs(id: string): Promise<{ logs: TaskLogEntry[] }> {
  return request(`/api/tasks/${encodeURIComponent(id)}/logs`)
}

export function createTasks(
  folderPaths: string[],
): Promise<{ tasks: Task[]; failures: { path: string; error: string }[] }> {
  return request('/api/tasks', {
    method: 'POST',
    body: JSON.stringify({ folderPaths }),
  })
}

export function cancelTask(id: string): Promise<Task> {
  return request(`/api/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST' })
}

export function searchProvider(provider: ProviderName, query: string): Promise<{ results: SearchResult[] }> {
  const qs = new URLSearchParams({ provider, query }).toString()
  return request(`/api/search?${qs}`)
}

export function tagFolder(
  path: string,
  provider: ProviderName,
  id: string,
): Promise<{ path: string; name: string; ref: SeriesRef }> {
  return request('/api/tag', {
    method: 'POST',
    body: JSON.stringify({ path, provider, id }),
  })
}

export { ApiError }
