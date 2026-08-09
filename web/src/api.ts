import type { BrowseResponse, ProviderName, SearchResult, SeriesRef, Task, TaskLogEntry } from './types'

class ApiError extends Error {
  status: number

  constructor(message: string, status: number) {
    super(message)
    this.status = status
  }
}

let onUnauthorized: (() => void) | null = null

/** Registers a callback fired whenever a request comes back 401, so the app
 * can fall back to the login screen if a session expires mid-use instead of
 * just showing a raw error. Login/logout/auth-status calls are exempt since
 * a 401 there is an expected, already-handled outcome. */
export function setUnauthorizedHandler(fn: () => void) {
  onUnauthorized = fn
}

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  })
  if (!res.ok) {
    if (res.status === 401 && !path.startsWith('/api/login') && !path.startsWith('/api/auth-status')) {
      onUnauthorized?.()
    }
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

export function getConfig(): Promise<{ libraryRoot: string; version: string; providers: ProviderName[] }> {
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

export function untagFolder(path: string): Promise<{ path: string; name: string }> {
  return request('/api/untag', {
    method: 'POST',
    body: JSON.stringify({ path }),
  })
}

export function cancelTask(id: string): Promise<Task> {
  return request(`/api/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST' })
}

export function deleteTask(id: string): Promise<{ ok: boolean }> {
  return request(`/api/tasks/${encodeURIComponent(id)}`, { method: 'DELETE' })
}

export function clearFinishedTasks(): Promise<{ deleted: number }> {
  return request('/api/tasks', { method: 'DELETE' })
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

export function getAuthStatus(): Promise<{ authEnabled: boolean; authenticated: boolean }> {
  return request('/api/auth-status')
}

export function login(username: string, password: string): Promise<{ ok: boolean }> {
  return request('/api/login', {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  })
}

export function logout(): Promise<{ ok: boolean }> {
  return request('/api/logout', { method: 'POST' })
}

export { ApiError }
