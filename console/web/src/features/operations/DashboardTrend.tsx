import { useState, useRef, useEffect, type KeyboardEvent } from 'react'
import type { Report } from '../../api/dashboard'
import { Button } from '../../shared/components/Button'
import { downloadReportCsv } from './reportCsv'

const metrics = { new: '新增用户', active: '登录用户', logins: '登录成功', failed: '密码验证失败' }
type Metric = keyof typeof metrics

export function DashboardTrend({
  series,
  complete,
}: {
  series: Report['days']
  complete: boolean
}) {
  const [metric, choose] = useState<Metric>('new')
  const [focus, setFocus] = useState(series.length - 1)
  const chart = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const el = chart.current
    if (el) el.scrollLeft = el.scrollWidth
  }, [series.length])
  function move(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    const end = series.length - 1
    const next = new Map([
      ['ArrowLeft', Math.max(0, index - 1)],
      ['ArrowRight', Math.min(end, index + 1)],
      ['Home', 0],
      ['End', end],
    ]).get(event.key)
    if (next === undefined) return
    event.preventDefault()
    chart.current?.querySelectorAll('button')[next]?.focus()
  }
  const today = series[series.length - 1]!
  const peak = Math.max(...series.map((d) => d[metric]))
  const peakDay = series.find((d) => d[metric] === peak)!
  const max = Math.max(4, Math.ceil(peak / 4) * 4)
  function download() {
    if (!complete) return
    downloadReportCsv('authova-' + series[0]!.date + '-' + today.date + '.csv', [
      '日期 UTC+8,新增用户,登录用户,成功会话,密码验证失败',
      ...series.map((d) => [d.date, d.new, d.active, d.logins, d.failed].join(',')),
    ])
  }
  return (
    <section className="panel">
      <div className="page-head">
        <h2 className="section-title">用户趋势</h2>
        <Button size="sm" disabled={!complete} onClick={download}>
          导出每日 CSV
        </Button>
      </div>
      <div className="ops-controls trend-picker">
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
      <div className="chart-frame">
        <div className="chart-scale" aria-hidden="true">
          {[4, 3, 2, 1, 0].map((n) => (
            <span key={n}>{((max * n) / 4).toLocaleString('zh-CN')}</span>
          ))}
        </div>
        <div ref={chart} className="ops-chart" role="group" aria-label={metrics[metric]}>
          {series.map((d, i) => (
            <button
              type="button"
              key={d.date}
              aria-label={d.date + ' ' + metrics[metric] + ' ' + d[metric]}
              aria-pressed={focus === i}
              tabIndex={focus === i ? 0 : -1}
              onKeyDown={(e) => move(e, i)}
              onFocus={() => setFocus(i)}
              onMouseEnter={() => {
                if (!chart.current?.contains(document.activeElement)) setFocus(i)
              }}
              onClick={() => setFocus(i)}
            >
              <span className="bar-date" aria-hidden="true">
                {d.date.slice(5).replace('-', '/')}
              </span>
              <i hidden={d[metric] === 0} style={{ height: (d[metric] / max) * 100 + '%' }} />
            </button>
          ))}
        </div>
      </div>
      <div className="ops-axis">
        <Button size="sm" onClick={() => chart.current?.querySelector('button')?.focus()}>
          首日 {series[0]!.date.slice(5)}
        </Button>
        <span>
          {peak
            ? peakDay.date.slice(5) + ' 峰值 ' + peak.toLocaleString('zh-CN')
            : '本周期数值均为 0'}
        </span>
        <Button
          size="sm"
          onClick={() =>
            chart.current?.querySelector<HTMLButtonElement>('button:last-child')?.focus()
          }
        >
          末日 {today.date.slice(5)}
        </Button>
      </div>
      <p className="form-help">
        登录按创建会话计，各应用内按日去重。密码成功率仅按启用采集后留存的验证事件计算，不含后续
        MFA。失败次数为已记录值。
      </p>
    </section>
  )
}
