import { useCallback, useEffect, useMemo, useState } from 'react'
import type { DirEntry, ProviderName } from '../types'
import { ApiError, browse, createTasks, tagFolder, untagFolder } from '../api'
import { baseName, providerUrl } from '../format'
import { AddTagDialog } from './AddTagDialog'

interface Props {
  onOrganizeStarted: (count: number) => void
}

export function Library({ onOrganizeStarted }: Props) {
  const [root, setRoot] = useState<string | null>(null)
  const [path, setPath] = useState<string>('')
  const [parent, setParent] = useState<string>('')
  const [entries, setEntries] = useState<DirEntry[]>([])
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const [filterText, setFilterText] = useState('')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState<string | null>(null)
  const [submitting, setSubmitting] = useState(false)
  const [taggingEntry, setTaggingEntry] = useState<DirEntry | null>(null)

  const load = useCallback((target: string) => {
    setLoading(true)
    setError(null)
    browse(target)
      .then((resp) => {
        setRoot(resp.root)
        setPath(resp.path)
        setParent(resp.parent)
        setEntries(resp.entries)
      })
      .catch((e) => setError(e instanceof ApiError ? e.message : String(e)))
      .finally(() => setLoading(false))
  }, [])

  useEffect(() => {
    load('')
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const filtered = useMemo(() => {
    const q = filterText.trim().toLowerCase()
    if (!q) return entries
    return entries.filter((e) => e.name.toLowerCase().includes(q))
  }, [entries, filterText])

  const breadcrumbs = useMemo(() => {
    if (!root || !path) return []
    const rel = path.startsWith(root) ? path.slice(root.length) : path
    const parts = rel.split('/').filter(Boolean)
    const crumbs: { label: string; path: string }[] = [{ label: rootLabel(root), path: root }]
    let acc = root
    for (const part of parts) {
      acc = acc.endsWith('/') ? acc + part : acc + '/' + part
      crumbs.push({ label: part, path: acc })
    }
    return crumbs
  }, [root, path])

  function toggle(p: string) {
    setSelected((prev) => {
      const next = new Set(prev)
      if (next.has(p)) next.delete(p)
      else next.add(p)
      return next
    })
  }

  // Only folders are valid organize targets - files show up for visibility
  // but can't be selected or navigated into.
  const selectableVisible = useMemo(() => filtered.filter((e) => e.isDir), [filtered])
  const allVisibleSelected = selectableVisible.length > 0 && selectableVisible.every((e) => selected.has(e.path))

  function toggleAllVisible() {
    setSelected((prev) => {
      const next = new Set(prev)
      if (allVisibleSelected) {
        selectableVisible.forEach((e) => next.delete(e.path))
      } else {
        selectableVisible.forEach((e) => next.add(e.path))
      }
      return next
    })
  }

  // Root itself is the whole library, not a series folder - never a valid
  // organize target - so this only ever allows folders actually browsed
  // into. `root` and `path` both start out empty before the first load
  // resolves, hence the extra checks beyond a plain path !== root.
  const canOrganizeCurrent = Boolean(root) && Boolean(path) && path !== root

  async function organizeFolders(paths: string[], onQueued?: () => void) {
    if (paths.length === 0) return
    setSubmitting(true)
    try {
      const { tasks, failures } = await createTasks(paths)
      onQueued?.()
      if (failures.length > 0) {
        setError(`${tasks.length} folder(s) queued, but ${failures.length} failed: ${failures[0].error}`)
      }
      onOrganizeStarted(tasks.length)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : String(e))
    } finally {
      setSubmitting(false)
    }
  }

  function handleOrganizeSelected() {
    organizeFolders([...selected], () => setSelected(new Set()))
  }

  function handleOrganizeCurrent() {
    organizeFolders([path])
  }

  async function handleAddTag(provider: ProviderName, id: string) {
    if (!taggingEntry) return
    await tagFolder(taggingEntry.path, provider, id)
    setTaggingEntry(null)
    load(path)
  }

  async function handleRemoveTag(entry: DirEntry) {
    try {
      await untagFolder(entry.path)
      load(path)
    } catch (e) {
      setError(e instanceof ApiError ? e.message : String(e))
    }
  }

  return (
    <div className="library">
      <div className="library-toolbar">
        <div className="breadcrumbs">
          {parent !== '' || path !== root ? (
            <button className="btn btn-sm btn-ghost" onClick={() => load(parent)} disabled={!path || path === root}>
              ↑ Up
            </button>
          ) : null}
          {breadcrumbs.map((c, i) => (
            <span key={c.path} className="breadcrumb-segment">
              {i > 0 && <span className="breadcrumb-sep">/</span>}
              <button className="breadcrumb-btn" onClick={() => load(c.path)} disabled={c.path === path}>
                {c.label}
              </button>
            </span>
          ))}
        </div>
        <input
          className="filter-input"
          placeholder="Filter folders…"
          value={filterText}
          onChange={(e) => setFilterText(e.target.value)}
        />
      </div>

      {error && <div className="alert alert-error">{error}</div>}

      <div className="card entry-list">
        <div className="entry-row entry-row-header">
          <input type="checkbox" checked={allVisibleSelected} onChange={toggleAllVisible} disabled={filtered.length === 0} />
          <span className="entry-name-header">Name</span>
          <span className="entry-tag-header">Provider tag</span>
        </div>

        {loading && <div className="empty-state">Loading…</div>}
        {!loading && filtered.length === 0 && <div className="empty-state">Nothing here.</div>}
        {!loading &&
          filtered.map((e) =>
            e.isDir ? (
              <div key={e.path} className="entry-row" onDoubleClick={() => load(e.path)}>
                <input type="checkbox" checked={selected.has(e.path)} onChange={() => toggle(e.path)} />
                <div className="entry-name-cell">
                  <button className="entry-name" onClick={() => load(e.path)} title="Open folder">
                    📁 {e.name}
                  </button>
                  {e.isOrganized && (
                    <span className="organized-badge" title="Already organized - matches what Mangarium last wrote here">
                      ✓
                    </span>
                  )}
                </div>
                <span className="entry-tag">
                  {e.ref ? (
                    <>
                      <a
                        className="badge tag-badge"
                        href={providerUrl(e.ref)}
                        target="_blank"
                        rel="noopener noreferrer"
                        onClick={(ev) => ev.stopPropagation()}
                        title={`Open on ${e.ref.provider}`}
                      >
                        {e.ref.provider} #{e.ref.id} ↗
                      </a>
                      <button
                        type="button"
                        className="btn btn-sm btn-ghost tag-remove-btn"
                        title="Remove tag"
                        onClick={(ev) => {
                          ev.stopPropagation()
                          handleRemoveTag(e)
                        }}
                      >
                        ✕
                      </button>
                    </>
                  ) : (
                    <button
                      className="btn btn-sm btn-ghost tag-add-btn"
                      onClick={(ev) => {
                        ev.stopPropagation()
                        setTaggingEntry(e)
                      }}
                    >
                      + Add tag
                    </button>
                  )}
                </span>
              </div>
            ) : (
              <div key={e.path} className="entry-row entry-row-file">
                <input type="checkbox" disabled title="Files can't be organized directly - select their containing folder" />
                <span className="entry-name entry-name-file" title={e.name}>
                  📄 {e.name}
                </span>
                <span className="entry-tag" />
              </div>
            ),
          )}
      </div>

      <div className="library-footer">
        <span className="task-muted">
          {selected.size} folder{selected.size === 1 ? '' : 's'} selected
        </span>
        <div className="library-footer-actions">
          {canOrganizeCurrent && (
            <button className="btn btn-ghost" disabled={submitting} onClick={handleOrganizeCurrent} title={path}>
              Organize "{baseName(path)}"
            </button>
          )}
          <button className="btn btn-primary" disabled={selected.size === 0 || submitting} onClick={handleOrganizeSelected}>
            {submitting ? 'Queuing…' : `Organize ${selected.size > 0 ? selected.size : ''}`.trim()}
          </button>
        </div>
      </div>

      {taggingEntry && (
        <AddTagDialog folderName={taggingEntry.name} onSubmit={handleAddTag} onDismiss={() => setTaggingEntry(null)} />
      )}
    </div>
  )
}

function rootLabel(root: string): string {
  const parts = root.replace(/\/+$/, '').split('/')
  return parts[parts.length - 1] || root
}
