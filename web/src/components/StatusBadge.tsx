import type { TaskStatus } from '../types'

const STYLES: Record<TaskStatus, { label: string; color: string; bg: string; pulse?: boolean }> = {
  pending: { label: 'Pending', color: 'var(--gray)', bg: 'var(--gray-bg)' },
  running: { label: 'Running', color: 'var(--blue)', bg: 'var(--blue-bg)', pulse: true },
  cancelling: { label: 'Cancelling', color: 'var(--amber)', bg: 'var(--amber-bg)', pulse: true },
  cancelled: { label: 'Cancelled', color: 'var(--amber)', bg: 'var(--amber-bg)' },
  completed: { label: 'Completed', color: 'var(--green)', bg: 'var(--green-bg)' },
  completed_with_warnings: { label: 'Warning', color: 'var(--amber)', bg: 'var(--amber-bg)' },
  failed: { label: 'Failed', color: 'var(--red)', bg: 'var(--red-bg)' },
}

export function StatusBadge({ status }: { status: TaskStatus }) {
  const s = STYLES[status]
  return (
    <span className="badge" style={{ color: s.color, background: s.bg }}>
      {s.pulse && <span className="badge-dot" style={{ background: s.color }} />}
      {s.label}
    </span>
  )
}
