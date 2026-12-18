import { useState } from 'react'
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
  const today = series[series.length - 1]!
  const peak = Math.max(...series.map((d) => d[metric]))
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
            <i style={{ height: (d[metric] / Math.max(1, peak)) * 100 + '%' }} />
          </button>
        ))}
      </div>
      <div className="ops-axis">
        <span>{series[0]!.date}</span>
        <span>峰值 {peak}</span>
        <span>{today.date}</span>
      </div>
      <p className="form-help">
        登录按创建会话计，各应用内按日去重。密码成功率仅按启用采集后留存的验证事件计算，不含后续
        MFA。失败次数为已记录值。
      </p>
    </section>
  )
}
