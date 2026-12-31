import { readView } from './recoverableRead'
import { ApiError } from './client'
import { endpoint, type RecordRow, type Detail } from './accountTypes'
import type { AuditEvent } from './types'
export async function accountDetail(app: string, id: string, signal: AbortSignal) {
  const d = await readView<Detail>(endpoint(app), {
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
  const page = await readView<{ items: RecordRow[]; next: string }>(path, {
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
  const page = await readView<{ items: AuditEvent[]; next_cursor: string | null }>(endpoint(app), {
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
  const page = await readView<{ items: (Device | EventRow)[]; next: string }>(path, {
    query,
    signal,
  })
  checkPage(page.items, page.next, query.cursor)
  return page
}

type ProjectPage = {
  user: string
  memberships: {
    organization: string
    name: string
    organization_status: string
    role: string
    status: string
  }[]
  items: { organization: string; id: string; name: string; status: string; client_status: string }[]
  next: string
}

export async function userProjects(app: string, user: string, cursor: string, signal: AbortSignal) {
  const page = await readView<ProjectPage>(endpoint(app), {
    signal,
    query: { view: 'projects', user, cursor },
  })
  checkPage(page.items, page.next, cursor)
  if (
    page.user !== user ||
    !Array.isArray(page.memberships) ||
    page.memberships.length > 64 ||
    page.items.length > 25
  )
    throw Error('项目列表与账号不匹配')
  const orgs = new Set(page.memberships.map((m) => m.organization))
  if (
    orgs.size !== page.memberships.length ||
    page.memberships.some(
      (m) => !m.organization || !m.name || !m.role || !m.status || !m.organization_status,
    ) ||
    page.items.some(
      (p, i) =>
        !orgs.has(p.organization) ||
        !/^avc_[0-9a-f]{26}$/.test(p.id) ||
        p.id <= (page.items[i - 1]?.id ?? cursor) ||
        !['active', 'revoked'].includes(p.status) ||
        !p.client_status ||
        !p.name,
    ) ||
    (page.next && page.next !== page.items.at(-1)?.id)
  )
    throw Error('项目授权响应异常')
  return page
}
