import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { formatUnixSeconds } from '../../shared/utils/format'
import { commands, endpoint, type Command } from './accountTypes'
import { RulePanel } from './RulePanel'

type Counts = { total: number; disabled: number; risk: number; mfa: number; appeals: number }
type Job = {
  id: string
  revision: number
  maker: string
  state: string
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
const labels = {
  approve: '批准并执行',
  reject: '拒绝',
  pause: '暂停',
  resume: '继续',
  cancel: '取消任务',
  export: '创建报表',
}
const states: Record<string, string> = {
  pending: '待复核',
  approved: '已执行',
  rejected: '已拒绝',
  canceled: '已取消',
  paused: '已暂停',
  completed: '已完成',
  queued: '处理中',
}
type Intent = { action: keyof typeof labels; job?: Job }
function download(job: Job) {
  const lines = ['注册日期,总计,已禁用,标记风险,多因素认证,申诉中']
  for (const day of Object.keys(job.days ?? {}).sort()) {
    const row = job.days![day]!
    const values = [row.total, row.disabled, row.risk, row.mfa, row.appeals]
    if (!/^\d{4}-\d\d-\d\d$/.test(day) || values.some((x) => !Number.isSafeInteger(x) || x < 0))
      throw new Error('报表格式异常')
    lines.push([day, ...values].join(','))
  }
  const link = document.createElement('a')
  const url = URL.createObjectURL(
    new Blob(['\ufeff' + lines.join('\r\n')], { type: 'text/csv;charset=utf-8' }),
  )
  link.href = url
  link.download = 'authova-registration.csv'
  link.click()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}

function Review({ job, expanded = false }: { job: Job; expanded?: boolean }) {
  const c = job.command
  if (!c) return null
  return (
    <div className="work-review">
      <p>
        申请人 ID <code>{job.maker}</code>
      </p>
      <p>申请理由 · {c.reason}</p>
      {c.action === 'disable' && (
        <p>{c.until ? '封禁至 ' + formatUnixSeconds(c.until) : '永久封禁'}</p>
      )}
      <details open={expanded}>
        <summary>核对 {c.targets.length} 个目标账号 ID</summary>
        {c.targets.map((row) => (
          <p className="mono" key={row.id}>
            {row.id}
          </p>
        ))}
      </details>
    </div>
  )
}

export function JobCenter() {
  const { app, session } = useAppCapabilities()
  const [pages, setPages] = useState<string[]>([])
  const cursor = pages.at(-1) ?? ''
  const [days, period] = useState(30)
  const [intent, ask] = useState<Intent | null>(null)
  const [notice, note] = useState('')
  const path = endpoint(app.id)
  const state = useAsync(JSON.stringify([app.id, cursor]), (signal) =>
    apiFetch<JobPage>(path, { query: { view: 'work', cursor }, signal }),
  )
  const data = state.data
  const locked = state.refreshing || !!state.error
  const refresh = async () => {
    const ok = await state.reload()
    if (ok) note('列表已更新。')
    return ok
  }
  return (
    <section className="ops" aria-label="复核与报表">
      {session.operator?.role === 'owner' && <RulePanel path={path} />}
      <section className="panel ops">
        <div className="ops-line">
          <h3>复核与报表</h3>
          <Button disabled={state.refreshing} onClick={refresh}>
            刷新进度
          </Button>
        </div>
        <p className="form-help">
          任务保留 24
          小时。按注册日汇总账号状态，按北京时间分批统计，只导出日期和数量。每个应用最多同时保留 4
          个未完成报表。
        </p>
        {data?.can_export && (
          <div className="ops-controls">
            <select
              aria-label="报表时间范围"
              className="input"
              value={days}
              onChange={(e) => period(Number(e.target.value))}
            >
              {[7, 30, 90].map((n) => (
                <option key={n} value={n}>
                  最近 {n} 天
                </option>
              ))}
            </select>
            <Button
              variant="primary"
              disabled={!data || locked}
              onClick={() => ask({ action: 'export' })}
            >
              创建报表
            </Button>
          </div>
        )}
        {notice && <p role="status">{notice}</p>}
        {state.loading && <Loading />}
        {state.error && <ErrorNotice error={state.error} onRetry={refresh} />}
        {data && !data.items.length && <p>本页没有可见的任务。</p>}
        {data?.items.map((job) => {
          const mine = job.maker === data.viewer
          const action = (k: Intent['action']) => (
            <Button size="sm" disabled={locked} onClick={() => ask({ action: k, job })}>
              {labels[k]}
            </Button>
          )
          return (
            <article key={job.id} className="ops-device">
              <div className="ops-line">
                <strong>
                  {job.command
                    ? commands[job.command.action] + ' · ' + job.command.targets.length + ' 人'
                    : '注册报表 · 已统计 ' + job.rows.toLocaleString() + ' 人'}
                </strong>
                <span>{states[job.state] ?? '状态未知'}</span>
              </div>
              <p className="form-help">
                {mine ? '我提交的' : '其他管理员提交'} · 保留至 {formatUnixSeconds(job.expires)}
              </p>
              {job.kind === 'review' ? (
                <Review job={job} />
              ) : (
                <p>
                  {formatUnixSeconds(job.from!)} 至 {formatUnixSeconds(job.to! - 1)}
                </p>
              )}
              <div className="ops-controls">
                {job.state === 'pending' && data.owner && !mine && (
                  <>
                    {action('approve')}
                    {action('reject')}
                  </>
                )}
                {job.state === 'pending' && mine && (
                  <small>请另一位所有者复核，申请人不可自审。</small>
                )}
                {job.state === 'queued' && action('pause')}
                {job.state === 'paused' && action('resume')}
                {data.can_export &&
                  ['pending', 'queued', 'paused'].includes(job.state) &&
                  action('cancel')}
                {job.state === 'completed' && (
                  <Button
                    disabled={locked}
                    onClick={async () => {
                      try {
                        const current = await apiFetch<JobPage>(path, {
                          query: { view: 'work', cursor },
                        })
                        const report = current.items.find(
                          (row) =>
                            row.id === job.id &&
                            row.revision === job.revision &&
                            row.state === 'completed',
                        )
                        if (!report) {
                          note('报表已过期或列表有更新，请刷新进度。')
                          return
                        }
                        download(report)
                        note('汇总报表已生成。')
                      } catch {
                        note('未能重新核对报表，请刷新进度。')
                      }
                    }}
                  >
                    下载汇总 CSV
                  </Button>
                )}
              </div>
            </article>
          )
        })}
        <div className="ops-controls">
          {pages.length > 0 && <Button onClick={() => setPages(pages.slice(0, -1))}>上一页</Button>}
          {data?.next_cursor && (
            <Button disabled={locked} onClick={() => setPages([...pages, data.next_cursor])}>
              下一页
            </Button>
          )}
        </div>
      </section>
      {intent && (
        <ReasonDialog
          open
          title={labels[intent.action]}
          confirmLabel={labels[intent.action]}
          danger={intent.action === 'approve'}
          summary={
            intent.job ? (
              <Review job={intent.job} expanded />
            ) : (
              <p>按注册日汇总最近 {days} 天的新用户，不包含用户身份信息。</p>
            )
          }
          onClose={() => ask(null)}
          onReconcile={refresh}
          onSubmit={async (reason) => {
            const result = await apiFetch<Job>(path, {
              method: 'POST',
              query: { view: 'work' },
              body: {
                action: intent.action,
                reason,
                ...(intent.job ? { id: intent.job.id, revision: intent.job.revision } : { days }),
              },
            })
            if (!result?.id || !result.revision || (intent.job && result.id !== intent.job.id))
              throw new ApiError({
                status: 0,
                code: 'outcome_unknown',
                detail: '结果未核实，请刷新列表。',
              })
            ask(null)
            note(labels[intent.action] + '已提交，进度以列表为准。')
            if (pages.length) setPages([])
            else await state.reload()
          }}
        />
      )}
    </section>
  )
}
