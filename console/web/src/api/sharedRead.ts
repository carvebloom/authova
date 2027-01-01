// Share only simultaneous consumers. A later refresh (e.g. after a write)
// must never join an old response or inherit an exhausted retry budget.
import { checkReadSignal } from './client'

interface Flight {
  controller: AbortController
  result: Promise<unknown>
  readers: number
}

const flights = new WeakMap<AbortSignal, Map<string, Flight>>()

export function sharedRead<T>(
  session: AbortSignal,
  key: string,
  caller: AbortSignal | undefined,
  start: (signal: AbortSignal) => Promise<T>,
): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    if (caller) checkReadSignal(caller)
    checkReadSignal(session)
    const group = flights.get(session) ?? new Map<string, Flight>()
    flights.set(session, group)
    let flight = group.get(key)
    if (!flight || flight.controller.signal.aborted) {
      const controller = new AbortController()
      flight = { controller, result: start(controller.signal), readers: 0 }
      group.set(key, flight)
      queueMicrotask(() => {
        if (group.get(key) === flight) group.delete(key)
      })
    }
    const current = flight
    current.readers++
    let settled = false
    function finish() {
      if (settled) return false
      settled = true
      caller?.removeEventListener('abort', cancel)
      current.readers--
      return true
    }
    function cancel() {
      if (!finish()) return
      if (!current.readers) current.controller.abort()
      try {
        if (caller) checkReadSignal(caller)
      } catch (error) {
        reject(error)
      }
    }
    caller?.addEventListener('abort', cancel, { once: true })
    current.result.then(
      (value) => {
        if (!finish()) return
        try {
          checkReadSignal(session)
          resolve(value as T)
        } catch (error) {
          reject(error)
        }
      },
      (error) => {
        if (finish()) reject(error)
      },
    )
    if (caller?.aborted) cancel()
  })
}
