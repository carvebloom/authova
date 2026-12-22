import type { Reload } from './accountLabels'
import { useState } from 'react'
import { accountDetail } from '../../api/accountQueries'
import { useAppCapabilities } from '../../app/appContext'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { UserProjects } from './UserProjects'
import { formatTime } from '../../shared/utils/format'
import { SecurityTimeline } from './SecurityTimeline'
import { endpoint } from '../../api/accountTypes'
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
  const data = useAsync(app.id + ':' + id + ':' + generation, (signal) =>
    accountDetail(app.id, id, signal),
  )
  const [tab, setTab] = useState('安全')
  if (data.error && !data.data) return <ErrorNotice error={data.error} onRetry={data.reload} />
  if (!data.data) return <Loading />
  const d = data.data
  return (
    <section className="panel ops">
      {data.error && <ErrorNotice error={data.error} onRetry={data.reload} />}
      <div className="ops-controls">
        <strong>{d.active_count} 个有效会话</strong>
        <span className="form-help">有效会话数不代表在线设备数</span>
        <Button size="sm" loading={data.refreshing} onClick={data.reload}>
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
          <dl className="security-summary">
            <div>
              <dt>账号状态</dt>
              <dd>{statusLabel(d)}</dd>
            </div>
            <div>
              <dt>多因素认证</dt>
              <dd>{d.mfa ? '已开启' : '未开启'}</dd>
            </div>
            <div>
              <dt>风险标记</dt>
              <dd>{d.flag ? '已标记风险' : '未标记风险'}</dd>
            </div>
            <div>
              <dt>密码</dt>
              <dd>{d.reset ? '等待重置密码' : d.password ? '已设置' : '未设置'}</dd>
            </div>
            <div>
              <dt>最近登录（90 天内）</dt>
              <dd>{d.last ? formatTime(d.last) : '无可用记录'}</dd>
            </div>
            <div>
              <dt>今日密码失败</dt>
              <dd className={d.failures >= 5 ? 'ops-warning' : ''}>
                {d.failures} 次 {d.failures >= 5 ? ' · 请复核异常登录' : ''}
              </dd>
            </div>
          </dl>
        </>
      )}
      {tab === '组织与项目' ? (
        <UserProjects key={app.id + ':' + id} app={app.id} user={id} />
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
      {access.data?.actions.length ? (
        <details className="account-commands">
          <summary>账号管理</summary>
          <fieldset disabled={!!data.error || data.refreshing} className="operation-fields">
            <Actions
              access={access}
              rows={[d]}
              refresh={async () => {
                if (!(await data.reload())) return false
                return changed()
              }}
            />
          </fieldset>
        </details>
      ) : null}
    </section>
  )
}
