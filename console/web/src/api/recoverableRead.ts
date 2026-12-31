import {
  apiFetch,
  ApiError,
  checkReadSignal,
  currentViewSignal,
  type RequestOptions,
} from './client'

const listeners = new Set<() => void>()
let pending = 0
export const recoveringReads = {
  subscribe(listener: () => void) {
    listeners.add(listener)
    return () => {
      listeners.delete(listener)
    }
  },
  active: () => pending > 0,
}

function changed(delta: number) {
  pending += delta
  for (const listener of listeners) listener()
}

function pause(ms: number, signal: AbortSignal) {
  return new Promise<void>((resolve) => {
    const done = () => {
      clearTimeout(timer)
      signal.removeEventListener('abort', done)
      resolve()
    }
    const timer = setTimeout(done, ms)
    signal.addEventListener('abort', done, { once: true })
    if (signal.aborted) done()
  })
}

// Opt in only from read-only data views. No auth endpoints, writes, ambiguous
// outcomes or transport errors. All attempts share one request deadline.
// Absolute offsets include response time. Skip missed slots instead of replaying
// a burst after a slow response, leaving room for the last read to complete.
// Allow the fast MySQL profile to finish its observed 6–8s election before
// this attempt. Keep the same request count and the slower-cluster fallback.
const retryAt = [500, 1500, 3500, 8500, 12000, 17500, 23000]
export async function readView<T>(
  path: string,
  { query, signal }: Pick<RequestOptions, 'query' | 'signal'> = {},
): Promise<T> {
  const session = currentViewSignal()
  const deadline = AbortSignal.timeout(25_000)
  const budget = AbortSignal.any(signal ? [signal, session, deadline] : [session, deadline])
  const started = performance.now()
  let next = 0
  let recovering = false
  try {
    for (;;) {
      try {
        const result = await apiFetch<T>(path, { query, signal: budget })
        checkReadSignal(budget)
        return result
      } catch (error) {
        const elapsed = performance.now() - started
        while (next < retryAt.length && retryAt[next]! < elapsed + 100) next++
        const target = retryAt[next++]
        if (
          !(error instanceof ApiError) ||
          error.status !== 503 ||
          error.code !== 'dependency_unavailable' ||
          target === undefined ||
          budget.aborted
        )
          throw error
        if (!recovering) {
          recovering = true
          changed(1)
        }
        await pause(target - elapsed + Math.random() * 100, budget)
        checkReadSignal(budget)
      }
    }
  } finally {
    if (recovering) changed(-1)
  }
}
