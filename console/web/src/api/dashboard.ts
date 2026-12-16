import { apiFetch } from './client'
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
  recent: string[]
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
    !r.recent.every((x) => typeof x === 'string')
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
      page.items.some((a) => typeof a?.id !== 'string' || !a.id || typeof a.name !== 'string') ||
      (page.next_cursor != null && typeof page.next_cursor !== 'string')
    )
      throw Error('应用目录异常')
    apps.push(...page.items)
    cursor = page.next_cursor ?? undefined
    if (cursor && seen.has(cursor)) throw Error('应用目录游标重复')
    if (cursor) seen.add(cursor)
    if (cursor && (!page.items.length || apps.length >= 1000)) throw Error('应用目录不完整')
  } while (cursor)
  if (new Set(apps.map((a) => a.id)).size !== apps.length) throw Error('应用目录异常')
  return apps
}
export async function reports(apps: App[], days: number, signal: AbortSignal) {
  const rows: Row[] = []
  const unavailable: string[] = []
  const remaining = apps.values()
  async function worker() {
    for (const app of remaining) {
      if (signal.aborted) return
      try {
        const report = await apiFetch<Report>(
          '/apps/' + encodeURIComponent(app.id) + '/operations',
          {
            signal,
            query: { view: 'summary', days },
          },
        )
        if (
          !validReport(report, days) ||
          report.days.some((d, i) => rows.length && rows[0]!.report.days[i]!.date !== d.date)
        )
          throw Error('统计日期不一致')
        rows.push({ app, report })
      } catch {
        unavailable.push(app.name)
      }
    }
  }
  await Promise.all(Array.from({ length: Math.min(3, apps.length) }, worker))
  const order = new Map(apps.map((a, i) => [a.id, i]))
  rows.sort((a, b) => order.get(a.app.id)! - order.get(b.app.id)!)
  return { rows, unavailable }
}
