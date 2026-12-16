import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch } from '../../api/client'
import { listApps } from '../../api/endpoints'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { auditActionLabel } from '../audit/auditLabels'
import type { App } from '../../api/types'

type Day = {
  date: string
  new: number
  active: number
  logins: number
  verified: number
  failed: number
}
type Report = {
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
type Row = { app: App; report: Report }
const metrics = { new: '新增用户', active: '登录用户', logins: '登录成功', failed: '密码验证失败' }
type Metric = keyof typeof metrics
async function directory() {
  const apps: App[] = []
  let cursor: string | undefined
  do {
    const page = await listApps({ cursor, limit: 100 })
    apps.push(...page.items)
    cursor = page.next_cursor ?? undefined
    if (cursor && (!page.items.length || apps.length >= 1000)) throw Error('应用目录不完整')
  } while (cursor)
  if (new Set(apps.map((a) => a.id)).size !== apps.length) throw Error('应用目录异常')
  return apps
}
async function reports(apps: App[], days: number, signal: AbortSignal) {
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
          report.days.length !== days ||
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
export function Dashboard() {
  const list = useAsync('dashboard-apps', directory)
  const [id, select] = useState('')
  const [days, range] = useState(7)
  const apps = (list.data ?? []).filter((a) => !id || id === a.id)
  const data = useAsync(JSON.stringify([days, id, ...apps.map((a) => a.id)]), (signal) =>
    reports(apps, days, signal),
  )
  const rows = data.data?.rows ?? []
  return (
    <section className="ops">
      <div className="page-head">
        <div>
          <h1>数据概览</h1>
          <p className="page-sub">按应用账号统计 · 每日 00:00 更新日期（UTC+8）</p>
        </div>
        <div className="ops-controls">
          <select
            aria-label="统计应用"
            className="input"
            value={id}
            onChange={(e) => select(e.target.value)}
          >
            <option value="">全部可见应用</option>
            {list.data?.map((a) => (
              <option key={a.id} value={a.id}>
                {a.name} · {a.slug}
              </option>
            ))}
          </select>
          <select
            aria-label="统计周期"
            className="input"
            value={days}
            onChange={(e) => range(Number(e.target.value))}
          >
            {[7, 30, 90].map((n) => (
              <option key={n} value={n}>
                近 {n} 天
              </option>
            ))}
          </select>
          <Button icon="refresh" loading={data.refreshing} onClick={() => void data.reload()}>
            刷新
          </Button>
        </div>
      </div>
      {list.error ? (
        <ErrorNotice error={list.error} onRetry={list.reload} />
      ) : list.loading || data.loading || data.refreshing ? (
        <Loading />
      ) : data.error ? (
        <ErrorNotice error={data.error} onRetry={data.reload} />
      ) : (
        <>
          {!!data.data?.unavailable.length && (
            <p className="ops-warning" role="alert">
              统计不完整，以下应用未计入（权限不足或服务异常） · {data.data.unavailable.join('、')}
            </p>
          )}
          {rows.length ? (
            <Summary key={id + days} rows={rows} />
          ) : (
            <p>
              {apps.length ? '暂无可核实的数据' : '还没有应用。'}{' '}
              <Link className="table-link" to="/apps">
                查看应用
              </Link>
            </p>
          )}
        </>
      )}
    </section>
  )
}
function Summary({ rows }: { rows: Row[] }) {
  const [metric, choose] = useState<Metric>('new')
  const sum = (f: (r: Report) => number) => rows.reduce((n, x) => n + f(x.report), 0)
  const series = rows[0]!.report.days.map((d, i) => ({
    date: d.date,
    new: sum((r) => r.days[i]!.new),
    active: sum((r) => r.days[i]!.active),
    logins: sum((r) => r.days[i]!.logins),
    failed: sum((r) => r.days[i]!.failed),
    verified: sum((r) => r.days[i]!.verified),
  }))
  const verified = sum((r) => r.days.reduce((n, d) => n + d.verified, 0)),
    attempts = verified + sum((r) => r.days.reduce((n, d) => n + d.failed, 0))
  const today = series[series.length - 1]!
  const [focus, setFocus] = useState(series.length - 1)
  const max = Math.max(1, ...series.map((d) => d[metric]))
  const active = sum((r) => r.active)
  const rate = active ? ((100 * sum((r) => r.mfa)) / active).toFixed(1) + '%' : '—'
  const recent = rows
    .flatMap(({ app, report }) => report.recent.map((line) => ({ app, line })))
    .sort((a, b) => b.line.localeCompare(a.line))
    .slice(0, 6)
  function download() {
    const csv = [
      '日期 UTC+8,新增用户,登录用户,成功会话,密码验证失败',
      ...series.map((d) => [d.date, d.new, d.active, d.logins, d.failed].join(',')),
    ].join('\r\n')
    const link = document.createElement('a')
    link.href = URL.createObjectURL(new Blob(['\uFEFF', csv], { type: 'text/csv;charset=utf-8' }))
    link.download = 'authova-' + series[0]!.date + '-' + today.date + '.csv'
    link.click()
    setTimeout(() => URL.revokeObjectURL(link.href), 1000)
  }
  return (
    <>
      <div className="ops-metrics">
        {[
          ['累计账号', sum((r) => r.total)],
          ['今日新增', today.new],
          ['今日登录用户', today.active],
          ['有效会话', sum((r) => r.sessions)],
          ['禁用账号', sum((r) => r.disabled)],
          ['待复核', sum((r) => r.appeals)],
        ].map(([label, n]) => (
          <div key={label} className="panel">
            <span>{label}</span>
            <strong>{n}</strong>
          </div>
        ))}
      </div>
      <div className="ops-grid">
        <section className="panel">
          <div className="page-head">
            <h2 className="section-title">用户趋势</h2>
            <Button size="sm" onClick={download}>
              导出每日 CSV
            </Button>
          </div>
          <div className="ops-controls">
            {(Object.keys(metrics) as Metric[]).map((k) => (
              <Button
                size="sm"
                key={k}
                aria-pressed={metric === k}
                variant={metric === k ? 'primary' : 'secondary'}
                onClick={() => choose(k)}
              >
                {metrics[k]}
              </Button>
            ))}
          </div>
          <p aria-live="polite">
            {series[focus]!.date} · {metrics[metric]} <strong>{series[focus]![metric]}</strong>
          </p>
          <div className="ops-chart" aria-label={metrics[metric]}>
            {series.map((d, i) => (
              <button
                type="button"
                key={d.date}
                aria-label={d.date + ' ' + metrics[metric] + ' ' + d[metric]}
                aria-pressed={focus === i}
                onFocus={() => setFocus(i)}
                onMouseEnter={() => setFocus(i)}
                onClick={() => setFocus(i)}
              >
                <i style={{ height: (d[metric] / max) * 100 + '%' }} />
              </button>
            ))}
          </div>
          <div className="ops-axis">
            <span>{series[0]!.date}</span>
            <span>峰值 {max === 1 && !series.some((d) => d[metric]) ? 0 : max}</span>
            <span>{today.date}</span>
          </div>
          <p className="form-help">
            登录按创建会话计，各应用内按日去重。密码成功率仅按启用采集后留存的验证事件计算，不含后续
            MFA。失败次数为已记录值。
          </p>
        </section>
        <section className="panel">
          <h2 className="section-title">安全与活跃</h2>
          {[
            [
              '周期密码验证成功率',
              attempts ? ((verified * 100) / attempts).toFixed(1) + '%' : '暂无样本',
            ],
            ['今日密码失败 ≥ 5 次的账号', sum((r) => r.alerts)],
            ['人工风险标记', sum((r) => r.flagged)],
            ['启用账号 MFA 覆盖', rate],
            ['近 7 天登录用户', sum((r) => r.wau)],
            ['近 30 天登录用户', sum((r) => r.mau)],
          ].map(([k, n]) => (
            <div className="ops-line" key={k}>
              <span>{k}</span>
              <strong>{n}</strong>
            </div>
          ))}
          <h3>注册渠道</h3>
          <div className="ops-controls">
            {Object.entries({ email: '邮箱', phone: '手机', other: '其他', unknown: '未记录' }).map(
              ([k, v]) => (
                <span key={k}>
                  {v} {sum((r) => r.channels[k] ?? 0)}
                </span>
              ),
            )}
          </div>
        </section>
        <section className="panel">
          <h2 className="section-title">应用排行 · 周期新增</h2>
          {[...rows]
            .sort((a, b) => growth(b.report) - growth(a.report))
            .map(({ app, report: r }) => (
              <div className="ops-line" key={app.id}>
                <Link className="table-link" to={'/apps/' + app.id + '/users'}>
                  {app.name}
                </Link>
                <span>
                  新增 {growth(r)} · 今登录 {r.dau} · 待复核 {r.appeals}
                </span>
              </div>
            ))}
        </section>
        <section className="panel">
          <h2 className="section-title">最近动态</h2>
          {!recent.length && <p>本周期暂无记录</p>}
          {recent.map(({ app, line }, i) => (
            <div className="ops-line" key={i}>
              <span>
                {auditActionLabel(line.slice(17)) ?? line.slice(17)} · {app.name}
              </span>
              <small>{line.slice(5, 16)}</small>
            </div>
          ))}
        </section>
      </div>
    </>
  )
}
function growth(r: Report) {
  return r.days.reduce((n, d) => n + d.new, 0)
}
