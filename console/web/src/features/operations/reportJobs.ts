import { apiFetch } from '../../api/client'
import { commands, type Command } from './accountTypes'
type Counts = { total: number; disabled: number; risk: number; mfa: number; appeals: number }
export type Job = {
  id: string
  revision: number
  maker: string
  state: keyof typeof states
  expires: number
  rows: number
  kind: 'review' | 'export'
  from?: number
  to?: number
  command?: { targets: { id: string }[]; reason: string; action: Command; until: number }
  days?: Record<string, Counts>
}
type JobPage = {
  can_export: boolean
  items: Job[]
  viewer: string
  owner: boolean
  next_cursor: string
}
export const states = {
  pending: '待复核',
  approved: '已执行',
  rejected: '已拒绝',
  canceled: '已取消',
  paused: '已暂停',
  completed: '已完成',
  queued: '处理中',
}

function count(n: number) {
  return Number.isSafeInteger(n) && n >= 0
}
function text(v: string) {
  return typeof v === 'string' && v.length > 0
}
export function validJob(job: Job) {
  if (
    !job ||
    !text(job.id) ||
    !text(job.maker) ||
    !count(job.rows) ||
    !count(job.revision) ||
    job.revision === 0 ||
    !count(job.expires)
  )
    return false
  if (job.kind === 'review') {
    const c = job.command
    return (
      ['pending', 'approved', 'rejected', 'canceled'].includes(job.state) &&
      !!c &&
      typeof c.action === 'string' &&
      Object.hasOwn(commands, c.action) &&
      text(c.reason) &&
      count(c.until) &&
      Array.isArray(c.targets) &&
      c.targets.length > 0 &&
      c.targets.length <= 50 &&
      c.targets.every((row) => text(row?.id))
    )
  }
  return (
    job.kind === 'export' &&
    !job.command &&
    ['queued', 'paused', 'completed', 'canceled'].includes(job.state)
  )
}
export async function listJobs(path: string, cursor: string, signal: AbortSignal) {
  const data = await apiFetch<JobPage>(path, { query: { view: 'work', cursor }, signal })
  if (
    !Array.isArray(data?.items) ||
    data.items.length > 20 ||
    !data.items.every(validJob) ||
    new Set(data.items.map((j) => j.id)).size !== data.items.length ||
    typeof data.owner !== 'boolean' ||
    typeof data.can_export !== 'boolean' ||
    !text(data.viewer) ||
    typeof data.next_cursor !== 'string' ||
    (data.next_cursor && data.next_cursor === cursor)
  )
    throw new Error('任务列表格式异常')
  return data
}

export async function downloadCurrent(path: string, job: Job, signal: AbortSignal) {
  const report = await apiFetch<Job>(path, { query: { view: 'work', id: job.id }, signal })
  if (signal.aborted) return
  if (
    !validJob(report) ||
    report.id !== job.id ||
    report.revision !== job.revision ||
    report.state !== 'completed' ||
    report.kind !== 'export'
  )
    throw new Error('报表状态已变更')
  download(report)
}

function download(job: Job) {
  const lines = ['注册日期,总计,已禁用,标记风险,多因素认证,申诉中']
  let total = 0
  for (const day of Object.keys(job.days ?? {}).sort()) {
    const row = job.days![day]!
    const values = [row.total, row.disabled, row.risk, row.mfa, row.appeals]
    if (!/^\d{4}-\d\d-\d\d$/.test(day) || values.some((x) => !Number.isSafeInteger(x) || x < 0))
      throw new Error('报表格式异常')
    if (values.some((x) => x > row.total)) throw new Error('报表计数异常')
    total += row.total
    lines.push([day, ...values].join(','))
  }
  if (total !== job.rows) throw new Error('报表不完整')
  const link = document.createElement('a')
  const url = URL.createObjectURL(
    new Blob(['\ufeff' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' }),
  )
  link.href = url
  link.download = 'authova-registration.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
