import { apiFetch, ApiError, currentViewSignal, type RequestOptions } from './client'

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
const delays = [500, 1000, 2000, 3500, 5000, 5500, 5500]
export async function readView<T>(
  path: string,
  { query, signal }: Pick<RequestOptions, 'query' | 'signal'> = {},
): Promise<T> {
  const session = currentViewSignal()
  const deadline = AbortSignal.timeout(25_000)
  const budget = AbortSignal.any(signal ? [signal, session, deadline] : [session, deadline])
  let recovering = false
  try {
    for (let i = 0; ; i++) {
      try {
        const result = await apiFetch<T>(path, { query, signal: budget })
        if (recovering && budget.aborted) throw new ApiError({ status: 0, detail: '读取已取消。' })
        return result
      } catch (error) {
        const delay = delays[i]
        if (
          !(error instanceof ApiError) ||
          error.status !== 503 ||
          error.code !== 'dependency_unavailable' ||
          delay === undefined ||
          budget.aborted
        )
          throw error
        if (!recovering) {
          recovering = true
          changed(1)
        }
        await pause(delay + Math.random() * 100, budget)
        if (budget.aborted) throw error
      }
    }
  } finally {
    if (recovering) changed(-1)
  }
}
