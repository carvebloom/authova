import { apiFetch, ApiError } from './client'
import { endpoint, type RecordRow, type Detail } from './accountTypes'
import type { AuditEvent } from './types'
export async function accountDetail(app: string, id: string, signal: AbortSignal) {
  const d = await apiFetch<Detail>(endpoint(app), {
    signal,
    query: { view: 'detail', user: id },
  })
  if (d.id !== id) throw new ApiError({ status: 502, detail: '账号不匹配' })
  return d
}
function checkPage<T>(items: T[], next: string, cursor?: string) {
  if (
    !Array.isArray(items) ||
    typeof next !== 'string' ||
    (next && (next === cursor || !items.length))
  )
    throw Error('分页响应异常')
}
export async function listAccounts(
  path: string,
  filters: { cursor: string; status: string; from: string; to: string; limit: number },
  signal: AbortSignal,
) {
  const page = await apiFetch<{ items: RecordRow[]; next: string }>(path, {
    signal,
    query: { view: 'users', ...filters },
  })
  checkPage(page.items, page.next, filters.cursor)
  if (
    page.items.length > filters.limit ||
    page.items.some(
      (row) => typeof row?.id !== 'string' || !row.id || typeof row.status !== 'string',
    ) ||
    new Set(page.items.map((row) => row.id)).size !== page.items.length
  )
    throw Error('账号列表异常')
  return page
}
export async function readAudit(
  app: string,
  filters: Record<string, string | undefined>,
  cursor: string,
  signal: AbortSignal,
) {
  const page = await apiFetch<{ items: AuditEvent[]; next_cursor: string | null }>(endpoint(app), {
    signal,
    query: { ...filters, view: 'audit', cursor },
  })
  checkPage(page.items, page.next_cursor === null ? '' : page.next_cursor, cursor)
  return page
}
export type EventRow = {
  id: string
  action: string
  subject_id: string
  created_at: string
  reason?: string
}
export type Device = {
  id: string
  device: string
  created: string
  expires: string
  methods: string[]
  status: string
  valid: boolean
  network?: string
  client?: string
  ended?: string
  last_grant?: string
}

export async function timeline(
  path: string,
  query: Record<string, string | undefined>,
  signal: AbortSignal,
) {
  const page = await apiFetch<{ items: (Device | EventRow)[]; next: string }>(path, {
    query,
    signal,
  })
  checkPage(page.items, page.next, query.cursor)
  return page
}
