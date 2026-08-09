import { useEffect, useState } from 'react'
import type { Task, TaskLogEntry } from '../types'
import { StatusBadge } from './StatusBadge'
import { ProgressBar } from './ProgressBar'
import { baseName, relativeTime } from '../format'
import { getTaskLogs } from '../api'

const LOG_ICON: Record<TaskLogEntry['kind'], string> = {
  info: 'ℹ',
  file: '✓',
  warning: '⚠',
  error: '✕',
}

const CANCELABLE: Task['status'][] = ['pending', 'running', 'cancelling']

function progressTone(status: Task['status'], isCancelling: boolean): 'accent' | 'green' | 'amber' | 'red' {
  switch (status) {
    case 'failed':
      return 'red'
    case 'cancelled':
    case 'completed_with_warnings':
      return 'amber'
    case 'completed':
      return 'green'
    default:
      return isCancelling ? 'amber' : 'accent'
  }
}

interface Props {
  task: Task
  onRequestCancel: (task: Task) => void
  onRequestDelete: (task: Task) => void
  onRedo: (task: Task) => void
}

export function TaskRow({ task, onRequestCancel, onRequestDelete, onRedo }: Props) {
  const [expanded, setExpanded] = useState(false)
  const [logs, setLogs] = useState<TaskLogEntry[] | null>(null)
  const [loadingLogs, setLoadingLogs] = useState(false)

  const title = task.seriesTitle || baseName(task.folderPath)
  const canCancel = CANCELABLE.includes(task.status)
  const isCancelling = task.status === 'cancelling'
  const isFinished = !canCancel

  // Re-fetch the log whenever the row is expanded, and keep it live while
  // a task is still active by re-fetching each time the row's polled
  // progress changes - no separate log-specific polling loop needed.
  useEffect(() => {
    if (!expanded) return
    let cancelled = false
    setLoadingLogs((prev) => (logs === null ? true : prev))
    getTaskLogs(task.id).then(({ logs }) => {
      if (!cancelled) {
        setLogs(logs)
        setLoadingLogs(false)
      }
    })
    return () => {
      cancelled = true
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [expanded, task.processedFiles, task.status])

  return (
    <div className="task-row card">
      <div className="task-row-main" onClick={() => setExpanded((v) => !v)}>
        <button
          className={`chevron ${expanded ? 'chevron-open' : ''}`}
          aria-label="Toggle details"
          onClick={(e) => {
            e.stopPropagation()
            setExpanded((v) => !v)
          }}
        >
          ▸
        </button>

        <div className="task-row-info">
          <div className="task-row-title">
            <span className="task-title-text" title={task.folderPath}>
              {title}
            </span>
            <StatusBadge status={task.status} />
          </div>
          <div className="task-row-sub">
            {(task.status === 'failed' || task.status === 'completed_with_warnings') && task.error ? (
              <span className={task.status === 'failed' ? 'task-error' : 'task-warning'}>{task.error}</span>
            ) : task.currentFile ? (
              <span className="task-current-file" title={task.currentFile}>
                {baseName(task.currentFile)}
              </span>
            ) : (
              <span className="task-muted">{task.folderPath}</span>
            )}
          </div>
        </div>

        <div className="task-row-progress">
          <ProgressBar value={task.processedFiles} max={task.totalFiles} tone={progressTone(task.status, isCancelling)} />
          <span className="task-progress-label">
            {task.processedFiles}/{task.totalFiles || '?'}
          </span>
        </div>

        <div className="task-row-time">{relativeTime(task.finishedAt || task.startedAt || task.createdAt)}</div>

        <div className="task-row-actions" onClick={(e) => e.stopPropagation()}>
          {canCancel && (
            <button className="btn btn-sm btn-danger" disabled={isCancelling} onClick={() => onRequestCancel(task)}>
              {isCancelling ? 'Stopping…' : 'Cancel'}
            </button>
          )}
          {isFinished && (
            <>
              <button className="btn btn-sm btn-ghost" onClick={() => onRedo(task)}>
                Redo
              </button>
              <button className="btn btn-sm btn-danger" onClick={() => onRequestDelete(task)}>
                Remove
              </button>
            </>
          )}
        </div>
      </div>

      {expanded && (
        <div className="task-log">
          {loadingLogs && <div className="task-muted">Loading log…</div>}
          {!loadingLogs && logs && logs.length === 0 && <div className="task-muted">No log entries yet.</div>}
          {!loadingLogs &&
            logs?.map((l) => (
              <div key={l.id} className={`task-log-line task-log-${l.kind}`}>
                <span className="task-log-icon">{LOG_ICON[l.kind]}</span>
                <span className="task-log-message">{l.message}</span>
              </div>
            ))}
        </div>
      )}
    </div>
  )
}
