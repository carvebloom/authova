import { useState, useEffect, memo } from 'react'
import { Link } from 'react-router-dom'
import { directory, reports, type Row, type Report } from '../../api/dashboard'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { auditActionLabel } from '../audit/auditLabels'
import { summarize } from './dashboardSummary'
import { Metrics } from './Metrics'
import { DashboardTrend } from './DashboardTrend'

const eventTime = new Intl.DateTimeFormat('zh-CN', {
  timeZone: 'Asia/Shanghai',
  month: '2-digit',
  day: '2-digit',
  hour: '2-digit',
  minute: '2-digit',
  second: '2-digit',
  hourCycle: 'h23',
})
const reportingDay = () => Math.floor((Date.now() + 8 * 3600000) / 86400000)
export function Dashboard() {
  const [id, select] = useState('')
  const [days, range] = useState(7)
  const [search, setSearch] = useState('')

  const [date, setDate] = useState(reportingDay)
  useEffect(() => {
    const check = () => setDate(reportingDay())
    const timer = window.setInterval(check, 60000)
    document.addEventListener('visibilitychange', check)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', check)
    }
  }, [])
  const data = useAsync(JSON.stringify([days, id, date]), async (signal) => {
    const apps = await directory(signal)
    const selected = apps.filter((a) => !id || a.id === id)
    return {
      apps,
      missing: Boolean(id && !selected.length),
      ...(await reports(selected, days, signal)),
    }
  })
  // A failed refresh must not retain names from a previous authorization.
  const apps = data.error || data.refreshing ? [] : (data.data?.apps ?? [])
  const query = search.trim().toLowerCase()
  const options = apps.filter(
    (a) => a.id === id || [a.name, a.slug, a.id].some((v) => v?.toLowerCase().includes(query)),
  )
  const rows = data.data?.rows ?? []
  return (
    <section className="ops dashboard">
      <div className="page-head">
        <div>
          <h1>数据概览</h1>
          <p className="page-sub">按应用账号统计 · UTC+8 · 跨日自动刷新</p>
        </div>
        <div className="ops-controls">
          {(apps.length > 20 || search) && (
            <input
              className="input"
              type="search"
              aria-label="搜索统计应用"
              placeholder="搜索应用名称、标识或 ID"
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          )}
          <select
            aria-label="统计应用"
            className="input"
            value={id}
            onChange={(e) => select(e.target.value)}
          >
            <option value="">全部可见应用</option>
            {id && !options.some((a) => a.id === id) && (
              <option value={id} disabled>
                所选应用
              </option>
            )}
            {options.map((a) => (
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
      {data.loading || data.refreshing ? (
        <Loading />
      ) : data.error ? (
        <ErrorNotice error={data.error} onRetry={data.reload} />
      ) : data.data?.missing ? (
        <p role="alert">所选应用已不可见，请重新选择统计应用。</p>
      ) : (
        <>
          {!!data.data?.unavailable.length && (
            <p className="ops-warning" role="alert">
              统计不完整，{data.data.unavailable.length} 个应用未计入 ·{' '}
              {data.data.unavailable.slice(0, 5).join('、')}
              {data.data.unavailable.length > 5 ? ' 等' : ''}。数据补齐后可导出。
            </p>
          )}
          {rows.length ? (
            <Summary key={id + days} rows={rows} complete={!data.data?.unavailable.length} />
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
const Summary = memo(function Summary({ rows, complete }: { rows: Row[]; complete: boolean }) {
  const sum = (f: (r: Report) => number) => rows.reduce((n, x) => n + f(x.report), 0)
  const { series, recent, ranked } = summarize(rows)
  const verified = series.reduce((n, d) => n + d.verified, 0)
  const attempts = verified + series.reduce((n, d) => n + d.failed, 0)
  const today = series[series.length - 1]!
  const active = sum((r) => r.active)
  const rate = active ? ((100 * sum((r) => r.mfa)) / active).toFixed(1) + '%' : '—'
  return (
    <>
      <Metrics rows={rows} today={today} previous={series.at(-2)!} complete={complete} />
      <div className="ops-grid">
        <DashboardTrend series={series} complete={complete} />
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
              <span>
                {k === '人工风险标记' && complete && rows.length === 1 ? (
                  <Link
                    className="table-link"
                    to={'/apps/' + rows[0]!.app.id + '/users?status=risk'}
                  >
                    {k} →
                  </Link>
                ) : (
                  k
                )}
              </span>
              <strong>{typeof n === 'number' ? n.toLocaleString('zh-CN') : n}</strong>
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
        <AppRanking ranked={ranked} />
        <section className="panel">
          <h2 className="section-title">最近动态</h2>
          {!recent.length && <p>本周期暂无记录</p>}
          {recent.map(({ app, event }, i) => (
            <div className="ops-line" key={i}>
              <span>
                {auditActionLabel(event.action) ?? event.action} · {app.name}
              </span>
              <time dateTime={new Date(event.created_at * 1000).toISOString()}>
                {eventTime.format(event.created_at * 1000)}
              </time>
            </div>
          ))}
        </section>
      </div>
    </>
  )
})
const pageSize = 10
function AppRanking({ ranked }: { ranked: ReturnType<typeof summarize>['ranked'] }) {
  const [page, setPage] = useState(0)
  const lastPage = Math.ceil(ranked.length / pageSize) - 1
  const current = Math.min(page, lastPage)
  const start = current * pageSize
  return (
    <section className="panel">
      <h2 className="section-title">应用排行 · 周期新增</h2>
      {ranked.slice(start, start + pageSize).map(({ app, report: r, added }) => (
        <div className="ops-line" key={app.id}>
          <Link className="table-link" to={'/apps/' + app.id + '/users'}>
            {app.name}
          </Link>
          <span>
            新增 {added.toLocaleString('zh-CN')} · 今登录 {r.dau.toLocaleString('zh-CN')} ·{' '}
            <Link
              className="table-link"
              aria-label={`待复核 ${r.appeals} · ${app.name}`}
              to={'/apps/' + app.id + '/users?status=appeal'}
            >
              待复核 {r.appeals}
            </Link>
          </span>
        </div>
      ))}
      {lastPage > 0 && (
        <nav className="ops-controls" aria-label="应用排行翻页">
          <Button disabled={!current} onClick={() => setPage(current - 1)}>
            上一页
          </Button>
          <span aria-live="polite">
            {current + 1} / {lastPage + 1}
          </span>
          <Button disabled={current === lastPage} onClick={() => setPage(current + 1)}>
            下一页
          </Button>
        </nav>
      )}
    </section>
  )
}
