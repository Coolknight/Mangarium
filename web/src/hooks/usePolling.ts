import { useEffect, useRef } from 'react'

/**
 * Calls `fn` immediately and then every `intervalMs`, until the component
 * unmounts or a dependency changes. Used to keep the task dashboard live
 * without a websocket - the task list is small and this is a background
 * organize tool, not something that needs sub-second updates.
 */
export function usePolling(fn: () => void, intervalMs: number, deps: React.DependencyList = []) {
  const fnRef = useRef(fn)
  fnRef.current = fn

  // eslint-disable-next-line react-hooks/exhaustive-deps
  useEffect(() => {
    fnRef.current()
    const id = setInterval(() => fnRef.current(), intervalMs)
    return () => clearInterval(id)
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, deps)
}
