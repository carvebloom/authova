import {
  apiFetch,
  ApiError,
  buildUrl,
  checkReadSignal,
  currentViewSignal,
  type RequestOptions,
} from './client'
import { sharedRead } from './sharedRead'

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

// A successful retry is an early recovery hint for sleeping reads in the
// same session. Never wake other requests on an ordinary successful GET.
const recoveryHints = new WeakMap<AbortSignal, EventTarget>()

function pause(ms: number, signal: AbortSignal, hints: EventTarget) {
  return new Promise<void>((resolve) => {
    const done = () => {
      clearTimeout(timer)
      hints.removeEventListener('recovered', wake)
      signal.removeEventListener('abort', done)
      resolve()
    }
    const until = performance.now() + ms
    const wake = () => {
      clearTimeout(timer)
      timer = setTimeout(done, Math.min(until - performance.now(), 100 + Math.random() * 350))
    }
    let timer = setTimeout(done, ms)
    hints.addEventListener('recovered', wake, { once: true })
    signal.addEventListener('abort', done, { once: true })
    if (signal.aborted) done()
  })
}

// Opt in only from read-only data views. No auth endpoints, writes, ambiguous
// outcomes or transport errors. All attempts share one request deadline.
// Absolute offsets include response time. Skip missed slots instead of replaying
// a burst after a slow response, leaving room for the last read to complete.
// Spread later probes more widely. Preserve seven attempts after the initial
// request, with slots for both a five-second and an eight-second recovery.
const retryAt = [500, 1800, 5100, 8200, 11500, 17000, 22500]
export async function readView<T>(
  path: string,
  { query, signal }: Pick<RequestOptions, 'query' | 'signal'> = {},
): Promise<T> {
  const session = currentViewSignal()
  const snapshot = query && { ...query }
  return sharedRead(session, buildUrl(path, snapshot), signal, (cancel) =>
    retryRead<T>(path, snapshot, session, cancel),
  )
}

async function retryRead<T>(
  path: string,
  query: RequestOptions['query'],
  session: AbortSignal,
  signal: AbortSignal,
): Promise<T> {
  const hints = recoveryHints.get(session) ?? new EventTarget()
  recoveryHints.set(session, hints)
  const deadline = AbortSignal.timeout(25_000)
  const budget = AbortSignal.any([signal, session, deadline])
  const started = performance.now()
  let next = 0
  let recovering = false
  try {
    for (;;) {
      try {
        const result = await apiFetch<T>(path, { query, signal: budget })
        checkReadSignal(budget)
        if (recovering) hints.dispatchEvent(new Event('recovered'))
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
        await pause(target - elapsed + Math.random() * Math.min(450, target / 5), budget, hints)
        checkReadSignal(budget)
      }
    }
  } finally {
    if (recovering) changed(-1)
  }
}
