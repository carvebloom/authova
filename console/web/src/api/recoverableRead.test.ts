import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { advanceAuthGeneration, apiFetch } from './client'
import { listApps } from './appEndpoints'
import { recoveringReads } from './recoverableRead'
import { errorResponse, jsonResponse, stubFetch } from '../test/utils'

const down = () => errorResponse(503, { code: 'dependency_unavailable' })
beforeEach(() => {
  vi.useFakeTimers()
})
afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  expect(recoveringReads.active()).toBe(false)
})

it('recovers after an eight-second election without waiting for the 12s slot', async () => {
  const start = Date.now()
  const { calls } = stubFetch(() =>
    Date.now() - start < 8100 ? down() : jsonResponse({ items: [] }),
  )
  const request = listApps()
  await vi.advanceTimersByTimeAsync(8700)
  expect(recoveringReads.active()).toBe(false)
  await expect(request).resolves.toEqual({ items: [] })
  expect(calls).toHaveLength(5)
})

it('recovers a read across a 22s election with the same cursor', async () => {
  const start = Date.now()
  const { calls } = stubFetch(() =>
    Date.now() - start < 22000 ? down() : jsonResponse({ items: [] }),
  )
  const request = listApps({ cursor: 'abc' })
  await vi.advanceTimersByTimeAsync(100)
  expect(recoveringReads.active()).toBe(true)
  await vi.advanceTimersByTimeAsync(24000)
  await expect(request).resolves.toEqual({ items: [] })
  expect(calls).toHaveLength(8)
  expect(calls.every((c) => c.url === '/bff/apps?cursor=abc' && c.method === 'GET')).toBe(true)
})

it('ends persistent failure after seven waits', async () => {
  const { calls } = stubFetch(down)
  const result = expect(listApps()).rejects.toMatchObject({ status: 503 })
  await vi.advanceTimersByTimeAsync(24000)
  await result
  expect(calls).toHaveLength(8)
})

it.each(['cancel', 'session'])('stops waiting on %s change', async (kind) => {
  const controller = new AbortController()
  const { calls } = stubFetch(down)
  const result = expect(listApps({}, controller.signal)).rejects.toMatchObject({
    code: 'read_cancelled',
  })
  await vi.advanceTimersByTimeAsync(50)
  if (kind === 'cancel') controller.abort()
  else advanceAuthGeneration()
  await vi.advanceTimersByTimeAsync(1000)
  await result
  expect(calls).toHaveLength(1)
})

it('never replays writes, auth requests, unknown results, or access denials', async () => {
  const { calls } = stubFetch(down)
  await expect(apiFetch('/apps', { method: 'POST' })).rejects.toMatchObject({ status: 503 })
  await expect(apiFetch('/me')).rejects.toMatchObject({ status: 503 })
  expect(calls).toHaveLength(2)
  for (const status of [401, 403, 429, 503]) {
    const stub = stubFetch(() => errorResponse(status, { code: 'outcome_unknown' }))
    await expect(listApps()).rejects.toMatchObject({ status })
    expect(stub.calls).toHaveLength(1)
  }
})

it('skips missed slots and still reads at 23s after a slow 503', async () => {
  const start = Date.now()
  const { calls } = stubFetch(async () => {
    if (Date.now() - start >= 22000) return jsonResponse({ items: [] })
    await new Promise((resolve) => setTimeout(resolve, 3000))
    return down()
  })
  const result = listApps()
  await vi.advanceTimersByTimeAsync(24000)
  await expect(result).resolves.toEqual({ items: [] })
  expect(calls.length).toBeLessThan(8)
})

it('distinguishes cancelled reads from uncertain writes', async () => {
  const controller = new AbortController()
  controller.abort()
  stubFetch(() => {
    throw new Error('cancelled')
  })
  await expect(apiFetch('/apps', { signal: controller.signal })).rejects.toMatchObject({
    code: 'read_cancelled',
  })
  await expect(apiFetch('/apps', { method: 'POST' })).rejects.toMatchObject({
    code: null,
    status: 0,
  })
})

it('shares simultaneous reads but isolates cursors, cancellation and subsequent refresh', async () => {
  const { calls } = stubFetch(() => jsonResponse({ items: [] }))
  const ctrl = new AbortController()
  const cancelled = expect(listApps({}, ctrl.signal)).rejects.toMatchObject({
    code: 'read_cancelled',
  })
  const a = listApps()
  const b = listApps({ cursor: 'next' })
  ctrl.abort()
  await Promise.all([cancelled, a, b])
  expect(calls).toHaveLength(2)
  await listApps()
  expect(calls).toHaveLength(3)
})

it('shares a retry chain and recovers by six seconds when the service returns at five', async () => {
  const start = Date.now()
  const { calls } = stubFetch(() =>
    Date.now() - start < 5000 ? down() : jsonResponse({ items: [] }),
  )
  const batch = Promise.all(Array.from({ length: 50 }, () => listApps()))
  await vi.advanceTimersByTimeAsync(6000)
  expect(recoveringReads.active()).toBe(false)
  expect(await batch).toHaveLength(50)
  expect(calls).toHaveLength(4)
})

it('wakes a sleeping read when another retry in the same session succeeds', async () => {
  const start = Date.now()
  const { calls } = stubFetch(() =>
    Date.now() - start < 2600 ? down() : jsonResponse({ items: [] }),
  )
  const slow = listApps()
  await vi.advanceTimersByTimeAsync(2300)
  const fast = listApps({ cursor: 'next' })
  await vi.advanceTimersByTimeAsync(1300)
  expect(recoveringReads.active()).toBe(false)
  await Promise.all([slow, fast])
  expect(calls).toHaveLength(6)
})

it('drops all shared retries on logout without attaching the replacement session', async () => {
  const { calls } = stubFetch(down)
  const pending = [listApps(), listApps()].map((p) =>
    expect(p).rejects.toMatchObject({ code: 'read_cancelled' }),
  )
  await vi.advanceTimersByTimeAsync(10)
  advanceAuthGeneration()
  await Promise.all(pending)
  await vi.advanceTimersByTimeAsync(25000)
  expect(calls).toHaveLength(1)
})
