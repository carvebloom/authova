import { useCallback, useEffect, useRef } from 'react'

// Every reload allocates a new generation. Only the latest caller can
// succeed, even if React batches several reloads before the next effect.
export function useReloadResult() {
  const pending = useRef<{ generation: number; resolve: (ok: boolean) => void } | null>(null)
  const waitFor = useCallback((generation: number) => {
    pending.current?.resolve(false)
    return new Promise<boolean>((resolve) => {
      pending.current = { generation, resolve }
    })
  }, [])
  const settle = useCallback((generation: number, ok: boolean) => {
    const waiter = pending.current
    if (!waiter || waiter.generation > generation) return
    pending.current = null
    waiter.resolve(waiter.generation === generation && ok)
  }, [])
  useEffect(
    () => () => {
      pending.current?.resolve(false)
      pending.current = null
    },
    [],
  )
  return { waitFor, settle }
}
