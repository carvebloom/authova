import { useCallback, useEffect, useRef, useState } from 'react'
import { useReloadResult } from './useReloadResult'
import { ApiError } from '../../api/client'
import type { ListResponse } from '../../api/types'

export interface PagedListState<T> {
  items: T[]
  nextCursor: string | null
  error: ApiError | null
  loadMoreError: ApiError | null
  loading: boolean
  loadingMore: boolean
  /** 重新加载第一页；返回 Promise 结算本次加载成败，供权威读回流程等待 */
  reload: () => Promise<boolean>
  loadMore: () => void
}

interface Slot<T> {
  key: string
  items: T[]
  nextCursor: string | null
  error: ApiError | null
  loadMoreError: ApiError | null
  loading: boolean
  loadingMore: boolean
}

function checkPage<T>(page: ListResponse<T>, cursor?: string) {
  if (
    !Array.isArray(page?.items) ||
    page.items.some((item) => item == null) ||
    (page.next_cursor != null &&
      (typeof page.next_cursor !== 'string' || page.next_cursor === cursor))
  )
    throw new ApiError({ status: 502, detail: '列表响应异常，请重新加载。' })
}
function idleSlot<T>(key: string, loading: boolean): Slot<T> {
  return {
    key,
    items: [],
    nextCursor: null,
    error: null,
    loadMoreError: null,
    loading,
    loadingMore: false,
  }
}

/**
 * 契约列表统一为 {items, next_cursor} 游标分页。首页读取与翻页共享同一查询 generation：
 * - key 变化 / 停用在渲染期同步重置并推进 generation，旧 key 列表绝不随新 key 渲染；
 * - reload() 同步推进 generation：进行中的首页/翻页响应全部作废；
 * - effect cleanup 推进 generation：换 key / unmount 后迟到响应忽略；
 * - loadMore 以 {generation, cursor} 为锁：连击去重，旧 run 的响应既不能追加进新 key，
 *   也不能解除新 key 的在途锁（A→B→A 安全）。
 */
export function usePagedList<T>(
  key: string,
  fetchPage: (cursor: string | undefined, signal: AbortSignal) => Promise<ListResponse<T>>,
  enabled = true,
): PagedListState<T> {
  const [slot, setSlot] = useState<Slot<T>>(() => idleSlot(key, enabled))
  const gen = useRef(0)
  const cursors = useRef(new Set<string>())
  const pageInFlight = useRef<{ gen: number; cursor: string } | null>(null)
  const lifetime = useRef<AbortController | null>(null)
  const slotRef = useRef(slot)
  const fnRef = useRef(fetchPage)
  const [tick, setTick] = useState(0)
  const { waitFor, settle: settleWaiters } = useReloadResult()

  // ref 同步放入 effect，避免渲染期写 ref
  useEffect(() => {
    slotRef.current = slot
  }, [slot])
  useEffect(() => {
    fnRef.current = fetchPage
  })

  // 渲染期同步隔离 + generation 推进：key 变化或停用时立即丢弃旧数据、作废在途请求
  if (slot.key !== key) {
    gen.current += 1
    pageInFlight.current = null
    setSlot(idleSlot(key, enabled))
  } else if (
    !enabled &&
    (slot.items.length > 0 || slot.loading || slot.loadingMore || slot.error || slot.loadMoreError)
  ) {
    gen.current += 1
    pageInFlight.current = null
    setSlot(idleSlot(key, false))
  }

  const reload = useCallback((): Promise<boolean> => {
    if (!enabled) return Promise.resolve(false)
    gen.current += 1
    pageInFlight.current = null
    const p = waitFor(gen.current)
    setTick((t) => t + 1)
    return p
  }, [enabled, waitFor])

  useEffect(() => {
    if (!enabled) {
      settleWaiters(gen.current, false)
      return
    }
    cursors.current.clear()
    const current = gen.current
    const controller = new AbortController()
    lifetime.current = controller
    let cancelled = false
    setSlot((prev) => (prev.key === key ? { ...idleSlot(key, true) } : prev))
    fnRef
      .current(undefined, controller.signal)
      .then((res) => {
        if (cancelled || gen.current !== current) return
        checkPage(res)
        setSlot({ ...idleSlot(key, false), items: res.items, nextCursor: res.next_cursor })
        settleWaiters(current, true)
      })
      .catch((err: unknown) => {
        if (cancelled || gen.current !== current) return
        setSlot((prev) =>
          prev.key === key ? { ...prev, loading: false, error: ApiError.from(err) } : prev,
        )
        settleWaiters(current, false)
      })
    return () => {
      cancelled = true
      lifetime.current = null
      controller.abort()
      if (gen.current === current) gen.current += 1
      settleWaiters(current, false)
    }
    // fetchPage 经 fnRef 取最新；key 已完整表达查询身份
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [key, tick, enabled, settleWaiters])

  const loadMore = useCallback(() => {
    const cur = slotRef.current
    if (!enabled || cur.key !== key || cur.loading) return
    const cursor = cur.nextCursor
    // 互斥 + 去重：本 key 任何在途翻页都阻塞新翻页（锁绑定 generation）
    const signal = lifetime.current?.signal
    if (!signal || !cursor || pageInFlight.current !== null) return
    const current = gen.current
    pageInFlight.current = { gen: current, cursor }
    // 只能解除属于自己 generation 的锁
    const release = () => {
      if (pageInFlight.current?.gen === current) pageInFlight.current = null
    }
    setSlot((prev) =>
      prev.key === key && gen.current === current
        ? { ...prev, loadingMore: true, loadMoreError: null }
        : prev,
    )
    fnRef
      .current(cursor, signal)
      .then((res) => {
        release()
        if (gen.current !== current) return
        checkPage(res, cursor)
        if (res.next_cursor && cursors.current.has(res.next_cursor))
          throw new ApiError({ status: 502, detail: '分页位置重复，请刷新列表。' })
        cursors.current.add(cursor)
        setSlot((prev) => {
          // 游标已漂移（如 reload 抢先重置）则丢弃此次响应
          if (prev.key !== key || prev.nextCursor !== cursor) return prev
          return {
            ...prev,
            items: [...prev.items, ...res.items],
            nextCursor: res.next_cursor,
            loadingMore: false,
          }
        })
      })
      .catch((err: unknown) => {
        release()
        if (gen.current !== current) return
        const error = ApiError.from(err)
        setSlot((prev) => {
          if (prev.key !== key || gen.current !== current) return prev
          if (error.isAccessDenied) return { ...idleSlot<T>(key, false), error }
          return { ...prev, loadingMore: false, loadMoreError: error }
        })
      })
  }, [enabled, key])

  const valid = slot.key === key
  return {
    items: valid ? slot.items : [],
    nextCursor: valid ? slot.nextCursor : null,
    error: valid ? slot.error : null,
    loadMoreError: valid ? slot.loadMoreError : null,
    loading: !valid || slot.loading,
    loadingMore: valid && slot.loadingMore,
    reload,
    loadMore,
  }
}
