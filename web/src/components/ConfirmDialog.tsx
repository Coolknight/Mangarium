interface Props {
  title: string
  message: string
  confirmLabel: string
  onConfirm: () => void
  onDismiss: () => void
}

/** Generic destructive-action confirmation, used for bulk task operations
 * like "Clear finished" where a per-scenario dialog like CancelDialog
 * would be overkill. */
export function ConfirmDialog({ title, message, confirmLabel, onConfirm, onDismiss }: Props) {
  return (
    <div className="dialog-backdrop" onClick={onDismiss}>
      <div className="dialog card" onClick={(e) => e.stopPropagation()}>
        <h3>{title}</h3>
        <p>{message}</p>
        <div className="dialog-actions">
          <button className="btn" onClick={onDismiss}>
            Cancel
          </button>
          <button className="btn btn-danger" onClick={onConfirm}>
            {confirmLabel}
          </button>
        </div>
      </div>
    </div>
  )
}
