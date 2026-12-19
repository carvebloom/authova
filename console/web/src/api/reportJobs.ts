import { apiFetch, ApiError } from './client'
import { isCommand, type Command } from './accountTypes'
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
  command?: {
    targets: { id: string; epoch: number; revision: number }[]
    reason: string
    action: Command
    until: number
  }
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
  return typeof v === 'string' && v.trim().length > 0
}
export function validJob(job: Job) {
  if (
    !job ||
    !text(job.id) ||
    !text(job.maker) ||
    !count(job.rows) ||
    !count(job.revision) ||
    job.revision === 0 ||
    !count(job.expires) ||
    job.expires === 0
  )
    return false
  if (job.kind === 'review') {
    const c = job.command
    return (
      ['pending', 'approved', 'rejected', 'canceled'].includes(job.state) &&
      !!c &&
      isCommand(c.action) &&
      text(c.reason) &&
      count(c.until) &&
      (c.until === 0 || c.action === 'disable') &&
      Array.isArray(c.targets) &&
      c.targets.length > 0 &&
      c.targets.length <= 50 &&
      c.targets.every(
        (row) =>
          text(row?.id) &&
          row.id !== job.maker &&
          count(row.epoch) &&
          row.epoch > 0 &&
          count(row.revision),
      ) &&
      new Set(c.targets.map((row) => row.id)).size === c.targets.length
    )
  }
  return (
    job.kind === 'export' &&
    job.command === undefined &&
    typeof job.from === 'number' &&
    count(job.from) &&
    job.from > 0 &&
    typeof job.to === 'number' &&
    count(job.to) &&
    job.to > job.from &&
    job.to <= job.expires &&
    job.to - job.from <= 90 * 86400 &&
    ['queued', 'paused', 'completed', 'canceled'].includes(job.state)
  )
}
export async function listJobs(
  path: string,
  cursor: string,
  signal: AbortSignal,
  expected: Pick<JobPage, 'viewer' | 'owner'>,
) {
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
    (data.next_cursor &&
      (data.next_cursor === cursor || data.next_cursor !== data.items.at(-1)?.id))
  )
    throw new Error('任务列表格式异常')
  if (
    data.viewer !== expected.viewer ||
    data.owner !== expected.owner ||
    data.items.some(
      (job) =>
        (!data.owner && job.maker !== data.viewer) || (job.kind === 'export' && !data.can_export),
    )
  ) {
    throw new ApiError({ status: 403, detail: '任务权限已变更，请重新核对登录身份。' })
  }
  return data
}

export async function currentReport(path: string, job: Job, signal: AbortSignal) {
  const report = await apiFetch<Job>(path, { query: { view: 'work', id: job.id }, signal })
  if (signal.aborted) return
  if (
    !validJob(report) ||
    !sameJob(report, job) ||
    report.rows !== job.rows ||
    report.revision !== job.revision ||
    report.state !== 'completed' ||
    report.kind !== 'export'
  )
    throw new Error('报表状态已变更')
  return report
}
// Approval locks targets in sorted order. Compare by identity, not array order.
function sameCommand(a: Job['command'], b: Job['command']) {
  if (!a || !b) return a === b
  if (
    a.action !== b.action ||
    a.reason !== b.reason ||
    a.until !== b.until ||
    a.targets.length !== b.targets.length
  )
    return false
  const expected = new Map(b.targets.map((t) => [t.id, t]))
  return a.targets.every((t) => {
    const original = expected.get(t.id)
    return original?.epoch === t.epoch && original.revision === t.revision
  })
}

function sameJob(a: Job, b: Job) {
  return (
    a.id === b.id &&
    a.maker === b.maker &&
    a.kind === b.kind &&
    a.expires === b.expires &&
    a.from === b.from &&
    a.to === b.to &&
    sameCommand(a.command, b.command)
  )
}

const resultStates = {
  approve: 'approved',
  reject: 'rejected',
  cancel: 'canceled',
  pause: 'paused',
  resume: 'queued',
  export: 'queued',
} as const satisfies Record<string, Job['state']>

export type JobIntent =
  | { action: 'export'; job?: never }
  | { action: Exclude<keyof typeof resultStates, 'export'>; job: Job }

export async function changeJob(path: string, intent: JobIntent, days: number, reason: string) {
  const result = await apiFetch<Job>(path, {
    method: 'POST',
    query: { view: 'work' },
    body: {
      action: intent.action,
      reason,
      ...(intent.job ? { id: intent.job.id, revision: intent.job.revision } : { days }),
    },
  })
  if (
    !validJob(result) ||
    result.state !== resultStates[intent.action] ||
    (intent.job
      ? !sameJob(result, intent.job) || result.revision !== intent.job.revision + 1
      : intent.action !== 'export' || result.kind !== 'export' || result.revision !== 1)
  )
    throw new ApiError({
      status: 0,
      code: 'outcome_unknown',
      detail: '结果未核实，请刷新列表。',
    })
}
