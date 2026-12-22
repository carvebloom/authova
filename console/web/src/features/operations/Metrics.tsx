import { Link } from 'react-router-dom'
import type { Report, Row } from '../../api/dashboard'

type Day = Report['days'][number]
function difference(current: number, previous: number) {
  const delta = current - previous
  return delta === 0
    ? '与昨日全天相同'
    : '较昨日全天 ' + (delta > 0 ? '+' : '') + delta.toLocaleString('zh-CN')
}

export function Metrics({
  rows,
  today,
  previous,
  complete,
}: {
  rows: Row[]
  today: Day
  previous: Day
  complete: boolean
}) {
  const sum = (field: 'total' | 'sessions' | 'disabled' | 'appeals') =>
    rows.reduce((n, r) => n + r.report[field], 0)
  const app = complete && rows.length === 1 ? rows[0]!.app : null
  const cards = [
    { label: '累计账号', value: sum('total'), filter: '', hint: '含已禁用账号' },
    { label: '今日新增', value: today.new, hint: difference(today.new, previous.new) },
    { label: '今日登录用户', value: today.active, hint: difference(today.active, previous.active) },
    { label: '有效会话', value: sum('sessions'), hint: '不代表在线人数' },
    { label: '禁用账号', value: sum('disabled'), filter: 'disabled', hint: '所有可见应用' },
    { label: '待复核申诉', value: sum('appeals'), filter: 'appeal', hint: '按应用查看' },
  ]
  return (
    <div className="ops-metrics">
      {cards.map(({ label, value, filter, hint }) => {
        const link =
          app && filter !== undefined
            ? '/apps/' + app.id + '/users' + (filter ? '?status=' + filter : '')
            : null
        return (
          <div key={label} className="panel">
            <span>{label}</span>
            <strong>{value.toLocaleString('zh-CN')}</strong>
            {link ? (
              <Link className="table-link" aria-label={'查看' + label} to={link}>
                查看列表 →
              </Link>
            ) : (
              <small>{complete ? hint : '仅统计已加载应用'}</small>
            )}
          </div>
        )
      })}
    </div>
  )
}
