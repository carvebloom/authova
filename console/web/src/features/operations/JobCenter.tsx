import { ApiError } from '../../api/client'
import { commands } from './accountLabels'
import { useCursorHistory } from '../../shared/hooks/useCursorHistory'
import { CursorNavigation } from '../../shared/components/CursorNavigation'
import { useEffect, useRef, useState } from 'react'
import { listJobs, states, changeJob, type Job, type JobIntent } from '../../api/reportJobs'
import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { formatUnixSeconds } from '../../shared/utils/format'
import { endpoint } from '../../api/accountTypes'
import { RulePanel } from './RulePanel'
import { downloadCurrent } from './reportJobs'

const labels = {
  approve: '批准并执行',
  reject: '拒绝',
  pause: '暂停',
  resume: '继续',
  cancel: '取消任务',
  export: '创建报表',
} satisfies Record<JobIntent['action'], string>

function reportPeriod(job: Job) {
  return formatUnixSeconds(job.from) + ' 至 ' + formatUnixSeconds(job.to! - 1)
}

function JobSummary({ job, expanded = false }: { job: Job; expanded?: boolean }) {
  const c = job.command
  if (!c)
    return (
      <p>
        注册报表 · 已统计 {job.rows.toLocaleString()} 人<br />
        {reportPeriod(job)}
      </p>
    )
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
  const { app, session, canMutate } = useAppCapabilities()
  const actor = session.operator
  if (!actor || !canMutate) return null
  const scope = JSON.stringify([app.id, actor.id, actor.app_id, actor.role])
  return <JobPanel key={scope} appId={app.id} viewer={actor.id} owner={actor.role === 'owner'} />
}
function JobPanel({ appId, viewer, owner }: { appId: string; viewer: string; owner: boolean }) {
  const [busy, setBusy] = useState('')
  const request = useRef<AbortController | null>(null)
  const navigation = useCursorHistory(appId)
  const { cursor } = navigation
  const [days, period] = useState(30)
  const [intent, ask] = useState<JobIntent | null>(null)
  const [message, setMessage] = useState({ cursor, text: '' })
  const notice = message.cursor === cursor ? message.text : ''
  const note = (text: string) => setMessage({ cursor, text })
  const path = endpoint(appId)
  const state = useAsync(JSON.stringify([appId, cursor]), (signal) =>
    listJobs(path, cursor, signal, { viewer, owner }),
  )
  const data = state.data
  useEffect(
    () => () => {
      request.current?.abort()
    },
    [],
  )
  if (intent && state.error?.isAccessDenied) ask(null)
  const locked = !!busy || state.loading || state.refreshing || !!state.error || !!intent
  // The old intent captures a specific revision. Reconciliation must never
  // re-enable that snapshot or silently apply the action to a newer revision.
  const reconcile = async () => {
    if (!(await state.reload()))
      throw new ApiError({ status: 0, title: '核对失败', detail: '未能核对任务状态，请重试。' })
    ask(null)
    note('已刷新任务，请核对最新状态后重新选择操作。')
  }
  const refresh = async () => {
    const ok = await state.reload()
    if (ok) note('列表已更新。')
    return ok
  }
  return (
    <section className="ops" aria-label="复核与报表">
      {owner && <RulePanel path={path} />}
      <section className="panel ops">
        <div className="ops-line">
          <h3>复核与报表</h3>
          <Button disabled={locked} onClick={refresh}>
            刷新进度
          </Button>
        </div>
        <p className="form-help">
          任务保留 24
          小时。按注册日汇总账号状态，按北京时间分批统计，只导出日期和数量。每个应用最多同时保留 4
          个未完成报表。
        </p>
        {data?.can_export && navigation.page === 1 && (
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
        {data?.can_export && navigation.page > 1 && (
          <Button disabled={locked} onClick={navigation.reset}>
            返回第一页创建报表
          </Button>
        )}
        {notice && <p role="status">{notice}</p>}
        {state.loading && <Loading />}
        {state.error && <ErrorNotice error={state.error} onRetry={refresh} />}
        {data && !data.items.length && <p>本页没有可见的任务。</p>}
        {data?.items.map((job) => {
          const mine = job.maker === data.viewer
          const action = (k: Exclude<JobIntent['action'], 'export'>) => (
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
              {job.kind === 'review' ? <JobSummary job={job} /> : <p>{reportPeriod(job)}</p>}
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
                      if (request.current) return
                      const ctrl = new AbortController()
                      request.current = ctrl
                      setBusy(job.id)
                      try {
                        await downloadCurrent(path, job, ctrl.signal)
                        if (!ctrl.signal.aborted) note('汇总报表已生成。')
                      } catch {
                        if (!ctrl.signal.aborted) note('未能重新核对报表，请刷新进度。')
                      } finally {
                        request.current = null
                        if (!ctrl.signal.aborted) setBusy('')
                      }
                    }}
                  >
                    {busy === job.id ? '核对报表中…' : '下载汇总 CSV'}
                  </Button>
                )}
              </div>
            </article>
          )
        })}
        <CursorNavigation
          navigation={navigation}
          next={data?.next_cursor}
          busy={!!busy || state.refreshing || !!intent}
        />
      </section>
      {intent && (
        <ReasonDialog
          open
          title={labels[intent.action]}
          confirmLabel={labels[intent.action]}
          danger={intent.action === 'approve'}
          summary={
            intent.job ? (
              <JobSummary job={intent.job} expanded />
            ) : (
              <p>按注册日汇总最近 {days} 天的新用户，不包含用户身份信息。</p>
            )
          }
          onClose={() => ask(null)}
          onReconcile={reconcile}
          onSubmit={async (reason) => {
            await changeJob(path, intent, days, reason)
            ask(null)
            setMessage({ cursor: '', text: labels[intent.action] + '已提交，进度以列表为准。' })
            if (navigation.page > 1) navigation.reset()
            else await state.reload()
          }}
        />
      )}
    </section>
  )
}
