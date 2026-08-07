interface Props {
  seriesTitle: string
  onConfirm: () => void
  onDismiss: () => void
}

/**
 * Confirmation shown before cancelling a task that's already running (not
 * one still pending, which is cancelled outright with no archives touched
 * yet). Mangarium always finishes the archive it's mid-rewrite on before
 * honoring a cancel request, but everything after that point is simply
 * left as-is - this dialog makes sure the user understands that up front.
 */
export function CancelDialog({ seriesTitle, onConfirm, onDismiss }: Props) {
  return (
    <div className="dialog-backdrop" onClick={onDismiss}>
      <div className="dialog card" onClick={(e) => e.stopPropagation()}>
        <h3>Stop organizing "{seriesTitle}"?</h3>
        <p>
          Mangarium will finish the chapter or volume it's currently rewriting before stopping - it
          never leaves a half-unzipped archive behind. But any chapters it hasn't reached yet will stay
          exactly as they are, so the folder may end up <strong>partially organized</strong>: some
          chapters renamed and moved, others untouched.
        </p>
        <p className="dialog-hint">You can re-run organize on this folder later to pick up where it left off.</p>
        <div className="dialog-actions">
          <button className="btn" onClick={onDismiss}>
            Keep going
          </button>
          <button className="btn btn-danger" onClick={onConfirm}>
            Stop after current file
          </button>
        </div>
      </div>
    </div>
  )
}
