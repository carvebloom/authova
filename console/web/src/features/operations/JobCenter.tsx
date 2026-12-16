import { CursorNavigation, useCursorHistory } from '../../shared/components/CursorNavigation'
import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { formatUnixSeconds } from '../../shared/utils/format'
import { commands, endpoint } from './accountTypes'
import { RulePanel } from './RulePanel'

import { downloadCurrent, listJobs, states, validJob, type Job } from './reportJobs'
import { useEffect, useRef } from 'react'
const labels = {
  approve: '批准并执行',
  reject: '拒绝',
  pause: '暂停',
  resume: '继续',
  cancel: '取消任务',
  export: '创建报表',
}
type Intent = { action: keyof typeof labels; job?: Job }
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
  return <JobPanel key={app.id} appId={app.id} owner={session.operator?.role === 'owner'} />
}
function JobPanel({ appId, owner }: { appId: string; owner: boolean }) {
  const [busy, setBusy] = useState('')
  const request = useRef<AbortController | null>(null)
  const navigation = useCursorHistory(appId)
  const { cursor } = navigation
  const [days, period] = useState(30)
  const [intent, ask] = useState<Intent | null>(null)
  const [notice, note] = useState('')
  const path = endpoint(appId)
  const state = useAsync(JSON.stringify([appId, cursor]), (signal) =>
    listJobs(path, cursor, signal),
  )
  const data = state.data
  useEffect(
    () => () => {
      request.current?.abort()
    },
    [],
  )
  const locked = !!busy || state.refreshing || !!state.error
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
          busy={!!busy || state.refreshing}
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
            if (
              !validJob(result) ||
              (intent.job &&
                (result.id !== intent.job.id || result.revision !== intent.job.revision + 1))
            )
              throw new ApiError({
                status: 0,
                code: 'outcome_unknown',
                detail: '结果未核实，请刷新列表。',
              })
            ask(null)
            note(labels[intent.action] + '已提交，进度以列表为准。')
            if (navigation.page > 1) navigation.reset()
            else await state.reload()
          }}
        />
      )}
    </section>
  )
}
