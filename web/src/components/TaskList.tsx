import { useCallback, useState } from 'react'
import type { Task } from '../types'
import { cancelTask, clearFinishedTasks, createTasks, deleteTask, listTasks } from '../api'
import { usePolling } from '../hooks/usePolling'
import { TaskRow } from './TaskRow'
import { CancelDialog } from './CancelDialog'
import { ConfirmDialog } from './ConfirmDialog'
import { baseName } from '../format'

const ACTIVE: Task['status'][] = ['pending', 'running', 'cancelling']

export function TaskList() {
  const [tasks, setTasks] = useState<Task[]>([])
  const [loaded, setLoaded] = useState(false)
  const [pendingCancel, setPendingCancel] = useState<Task | null>(null)
  const [confirmingClearFinished, setConfirmingClearFinished] = useState(false)
  const [filter, setFilter] = useState<'all' | 'active' | 'done'>('all')

  const refresh = useCallback(() => {
    listTasks()
      .then(({ tasks }) => setTasks(tasks))
      .finally(() => setLoaded(true))
  }, [])

  usePolling(refresh, 2000, [refresh])

  const visible = tasks.filter((t) => {
    if (filter === 'active') return ACTIVE.includes(t.status)
    if (filter === 'done') return !ACTIVE.includes(t.status)
    return true
  })
  const activeCount = tasks.filter((t) => ACTIVE.includes(t.status)).length
  const finishedCount = tasks.length - activeCount

  async function confirmCancel() {
    if (!pendingCancel) return
    const task = pendingCancel
    setPendingCancel(null)
    await cancelTask(task.id)
    refresh()
  }

  function requestCancel(task: Task) {
    // A still-pending task hasn't touched any file yet - cancel it
    // immediately without the "we might leave things half-organized"
    // warning, since that risk doesn't apply.
    if (task.status === 'pending') {
      cancelTask(task.id).then(refresh)
      return
    }
    setPendingCancel(task)
  }

  // Removing a single finished task's history entry doesn't touch the
  // organized files themselves, so there's nothing risky enough here to
  // warrant a confirmation dialog - unlike the bulk "Clear finished" below.
  function requestDelete(task: Task) {
    deleteTask(task.id).then(refresh)
  }

  function requestRedo(task: Task) {
    createTasks([task.folderPath]).then(refresh)
  }

  async function confirmClearFinished() {
    setConfirmingClearFinished(false)
    await clearFinishedTasks()
    refresh()
  }

  return (
    <div className="task-list">
      <div className="task-list-header">
        <div className="tab-filter">
          <button className={`tab-filter-btn ${filter === 'all' ? 'active' : ''}`} onClick={() => setFilter('all')}>
            All <span className="tab-count">{tasks.length}</span>
          </button>
          <button className={`tab-filter-btn ${filter === 'active' ? 'active' : ''}`} onClick={() => setFilter('active')}>
            Active <span className="tab-count">{activeCount}</span>
          </button>
          <button className={`tab-filter-btn ${filter === 'done' ? 'active' : ''}`} onClick={() => setFilter('done')}>
            Done <span className="tab-count">{finishedCount}</span>
          </button>
        </div>
        <button className="btn btn-sm btn-ghost" disabled={finishedCount === 0} onClick={() => setConfirmingClearFinished(true)}>
          Clear finished
        </button>
      </div>

      {!loaded && <div className="empty-state">Loading tasks…</div>}
      {loaded && visible.length === 0 && (
        <div className="empty-state">
          No {filter === 'all' ? '' : filter} tasks yet. Head to the Library tab, select some folders, and hit
          Organize.
        </div>
      )}

      <div className="task-list-rows">
        {visible.map((t) => (
          <TaskRow key={t.id} task={t} onRequestCancel={requestCancel} onRequestDelete={requestDelete} onRedo={requestRedo} />
        ))}
      </div>

      {pendingCancel && (
        <CancelDialog
          seriesTitle={pendingCancel.seriesTitle || baseName(pendingCancel.folderPath)}
          onConfirm={confirmCancel}
          onDismiss={() => setPendingCancel(null)}
        />
      )}

      {confirmingClearFinished && (
        <ConfirmDialog
          title="Clear finished tasks?"
          message={`This removes ${finishedCount} finished task${finishedCount === 1 ? '' : 's'} from the list. It only clears their history here - it doesn't touch anything already organized on disk.`}
          confirmLabel="Clear finished"
          onConfirm={confirmClearFinished}
          onDismiss={() => setConfirmingClearFinished(false)}
        />
      )}
    </div>
  )
}
