import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { useAppCapabilities } from '../../app/appContext'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { formatTime } from '../../shared/utils/format'
import { SecurityTimeline } from './SecurityTimeline'
import { type Detail, endpoint, type Reload } from './accountTypes'
import { Actions } from './AccountActions'
import { statusLabel } from './accountStatus'

import type { useOperationAccess } from './useOperationAccess'
export function UserHistory({
  access,
  id,
  changed,
  generation,
  revoke,
}: {
  access: ReturnType<typeof useOperationAccess>
  id: string
  changed: Reload
  generation: number
  revoke?: (id: string) => void
}) {
  const { app } = useAppCapabilities()
  const data = useAsync(app.id + ':' + id + ':' + generation, async (signal) => {
    const d = await apiFetch<Detail>(endpoint(app.id), {
      signal,
      query: { view: 'detail', user: id },
    })
    if (d.id !== id) throw new ApiError({ status: 502, detail: '账号不匹配' })
    return d
  })
  const [tab, setTab] = useState('安全')
  if (data.error) return <ErrorNotice error={data.error} onRetry={data.reload} />
  if (!data.data || data.refreshing) return <Loading />
  const d = data.data
  return (
    <section className="panel ops">
      <div className="ops-controls">
        <strong>{d.active_count} 个有效会话</strong>
        <span className="form-help">有效会话数不代表在线设备数</span>
        <Button size="sm" onClick={data.reload}>
          刷新概况
        </Button>
      </div>
      {d.burst && <p className="ops-warning">最近 10 分钟内登录至少 3 次，请核对设备。</p>}
      {(d.changed_device || d.changed_network) && (
        <p className="form-help">
          最近两次登录的
          {[d.changed_device ? '设备类型' : '', d.changed_network ? '连接网段' : '']
            .filter(Boolean)
            .join('、')}
          不同，仅供复核。
        </p>
      )}
      <div className="ops-controls">
        {['安全', '登录记录', '设备', '组织与项目', '封禁与申诉', '审计'].map((k) => (
          <Button
            size="sm"
            key={k}
            aria-pressed={tab === k}
            variant={k === tab ? 'primary' : 'secondary'}
            onClick={() => setTab(k)}
          >
            {k}
          </Button>
        ))}
      </div>
      {tab === '安全' && (
        <>
          <p>
            {statusLabel(d)} · MFA {d.mfa ? '已开启' : '未开启'} ·{' '}
            {d.flag ? '已标记风险' : '未标记风险'} {d.reset ? '· 等待重置密码' : ''}
          </p>
          <p>最近登录（90 天内） · {d.last ? formatTime(d.last) : '无可用记录'}</p>
          <p className={d.failures >= 5 ? 'ops-warning' : ''}>
            今日已记录密码失败 {d.failures} 次 {d.failures >= 5 ? ' · 请复核异常登录' : ''}
          </p>
        </>
      )}
      {tab === '组织与项目' ? (
        <>
          {d.member ? (
            <p>
              {d.member.organization} · {d.member.role} · {d.member.status}
            </p>
          ) : (
            <p>未加入组织</p>
          )}
          {d.projects?.map((p) => (
            <div className="ops-line" key={p.id}>
              <span>
                {p.name} · {p.id}
              </span>
              {p.status === 'active' ? '已开放' : '已撤销'}
            </div>
          ))}
          {d.more_projects && '仅展示前 100 条项目授权'}
        </>
      ) : (
        tab !== '安全' && (
          <>
            {tab === '封禁与申诉' && (
              <p>
                {statusLabel(d)} · {d.appeal_text || '无待处理申诉'}
              </p>
            )}
            <SecurityTimeline
              key={tab}
              tab={tab}
              endpoint={endpoint(app.id)}
              user={id}
              revoke={revoke}
            />
          </>
        )
      )}
      <Actions
        access={access}
        rows={[d]}
        refresh={async () => {
          await Promise.all([data.reload(), changed()])
        }}
      />
    </section>
  )
}
