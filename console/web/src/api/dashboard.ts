import { readView } from './recoverableRead'
import { ApiError } from './client'
import { listApps } from './endpoints'
import type { App } from './types'
type Day = {
  date: string
  new: number
  active: number
  logins: number
  verified: number
  failed: number
}
export type Report = {
  days: Day[]
  total: number
  active: number
  disabled: number
  mfa: number
  flagged: number
  appeals: number
  sessions: number
  dau: number
  wau: number
  mau: number
  alerts: number
  channels: Record<string, number>
  recent: { created_at: number; action: string }[]
}
export type Row = { app: App; report: Report }
function count(value: number) {
  return Number.isSafeInteger(value) && value >= 0
}
function validReport(r: Report, days: number) {
  if (
    !Array.isArray(r?.days) ||
    r.days.length !== days ||
    ![
      r.total,
      r.disabled,
      r.active,
      r.mfa,
      r.flagged,
      r.appeals,
      r.sessions,
      r.dau,
      r.wau,
      r.mau,
      r.alerts,
    ].every(count) ||
    !r.channels ||
    typeof r.channels !== 'object' ||
    Array.isArray(r.channels) ||
    !Object.values(r.channels).every(count) ||
    !Array.isArray(r.recent) ||
    r.recent.length > 6 ||
    !r.recent.every(
      (x) =>
        count(x?.created_at) &&
        x.created_at > 0 &&
        x.created_at <= 253402300799 &&
        typeof x.action === 'string' &&
        x.action.trim().length > 0,
    )
  )
    return false
  return r.days.every((d, i) => {
    if (
      !/^\d{4}-\d{2}-\d{2}$/.test(d?.date) ||
      ![d.new, d.active, d.logins, d.verified, d.failed].every(count)
    )
      return false
    const stamp = Date.parse(d.date)
    return (
      Number.isFinite(stamp) &&
      new Date(stamp).toISOString().slice(0, 10) === d.date &&
      (!i || stamp - Date.parse(r.days[i - 1]!.date) === 86400000)
    )
  })
}
export async function directory(signal: AbortSignal) {
  const apps: App[] = []
  const seen = new Set<string>()
  let cursor: string | undefined
  do {
    signal.throwIfAborted()
    const page = await listApps({ cursor, limit: 100 }, signal)
    if (
      !Array.isArray(page?.items) ||
      page.items.length > 100 ||
      page.items.some(
        (a) =>
          typeof a?.id !== 'string' ||
          !a.id ||
          typeof a.name !== 'string' ||
          (a.slug !== undefined && typeof a.slug !== 'string'),
      ) ||
      (page.next_cursor != null && typeof page.next_cursor !== 'string')
    )
      throw Error('应用目录异常')
    apps.push(...page.items)
    cursor = page.next_cursor ?? undefined
    if (cursor && seen.has(cursor)) throw Error('应用目录游标重复')
    if (cursor) seen.add(cursor)
    if (apps.length > 1000 || (cursor && (!page.items.length || apps.length >= 1000)))
      throw Error('应用目录不完整')
  } while (cursor)
  if (new Set(apps.map((a) => a.id)).size !== apps.length) throw Error('应用目录异常')
  return apps
}

const batchSize = 20

async function fetchReports(group: App[], days: number, signal: AbortSignal) {
  const ids = group.map((a) => a.id)
  if (group.length === 1) {
    const id = ids[0]!
    const report = await readView<Report>('/apps/' + encodeURIComponent(id) + '/operations', {
      signal,
      query: { view: 'summary', days },
    })
    return { [id]: report }
  }
  const result = await readView<Record<string, Report>>('/apps/dashboard/summary', {
    signal,
    query: { ids: ids.join(','), days },
  })
  if (
    !result ||
    typeof result !== 'object' ||
    Array.isArray(result) ||
    Object.keys(result).some((id) => !ids.includes(id))
  )
    throw Error('统计应用范围异常')
  return result
}

export async function reports(apps: App[], days: number, signal: AbortSignal) {
  const batches: App[][] = []
  for (let i = 0; i < apps.length; i += batchSize) batches.push(apps.slice(i, i + batchSize))
  const remaining = batches.values()
  const results = new Map<string, Report>()
  const stop = new AbortController()
  const batchSignal = AbortSignal.any([signal, stop.signal])
  async function worker() {
    for (const group of remaining) {
      batchSignal.throwIfAborted()
      try {
        const batch = await fetchReports(group, days, batchSignal)
        for (const app of group) {
          const report = batch[app.id]
          if (report && validReport(report, days)) results.set(app.id, report)
        }
      } catch (error) {
        batchSignal.throwIfAborted()
        if (error instanceof ApiError && error.isAccessDenied) {
          stop.abort(error)
          throw error
        }
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(3, batches.length) }, worker))
  const rows: Row[] = []
  const unavailable: string[] = []
  for (const app of apps) {
    const report = results.get(app.id)
    if (
      !report ||
      report.days.some((d, i) => rows.length && rows[0]!.report.days[i]!.date !== d.date)
    )
      unavailable.push(app.name)
    else rows.push({ app, report })
  }
  return { rows, unavailable }
}
