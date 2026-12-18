import { useCursorHistory } from '../../shared/hooks/useCursorHistory'
import { useState } from 'react'
import { timeline, type Device } from '../../api/accountQueries'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { Loading } from '../../shared/components/States'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { formatTime } from '../../shared/utils/format'
import { auditActionLabel } from '../audit/auditLabels'

type Props = { endpoint: string; user: string; tab: string; revoke?: (id: string) => void }
const kinds = {
  auth: '全部登录与退出',
  success: '登录成功',
  failed: '密码失败',
  exit: '退出与下线',
}
const methods: Record<string, string> = {
  pwd: '密码',
  otp: '一次性验证码',
  passkey: '通行密钥',
  recovery: '恢复码',
}
const sessionActions = ['session.create', 'session.logout', 'session.revoke']

function DeviceCard({ item, revoke }: { item: Device; revoke?: Props['revoke'] }) {
  const end = item.ended ?? (item.status === 'expired' ? item.expires : undefined)
  const duration = end ? Math.floor((Date.parse(end) - Date.parse(item.created)) / 60000) : null
  return (
    <article className="ops-device">
      <div className="ops-controls">
        <strong>{item.device || '设备未记录'}</strong>
        <span className={item.valid ? 'ops-good' : ''}>
          {item.valid ? '有效' : item.status === 'expired' ? '已过期' : '已撤销'}
        </span>
        {item.valid && revoke && (
          <Button size="sm" variant="danger" onClick={() => revoke(item.id)}>
            下线此会话
          </Button>
        )}
      </div>
      <div className="ops-device-meta">
        <div>
          登录时间<strong>{formatTime(item.created)}</strong>
        </div>
        <div>
          最近签发令牌<strong>{item.last_grant ? formatTime(item.last_grant) : '无记录'}</strong>
        </div>
        <div>
          {item.ended ? '结束时间' : '到期时间'}
          <strong>{formatTime(item.ended ?? item.expires)}</strong>
        </div>
        <div>
          连接网段<strong>{item.network || '无记录'}</strong>
        </div>
        <div>
          认证方式
          <strong>{item.methods?.map((m) => methods[m] ?? m).join(' / ') || '无记录'}</strong>
        </div>
        {duration !== null && duration >= 0 && (
          <div>
            会话存续<strong>{duration === 0 ? '不足 1' : duration} 分钟</strong>
          </div>
        )}
      </div>
      <details>
        <summary>会话标识 · {item.id.slice(-8)}</summary>
        <small>会话 {item.id}</small>
        <small>客户端 {item.client || '未记录'}</small>
      </details>
    </article>
  )
}

export function SecurityTimeline({ endpoint, user, tab, revoke }: Props) {
  const devices = tab === '设备'
  const [days, setDays] = useState('7')
  const [kind, setKind] = useState(
    tab === '审计' ? 'all' : tab === '登录记录' ? 'auth' : 'moderation',
  )
  const navigation = useCursorHistory(JSON.stringify([endpoint, user, tab, kind, days]))
  const query = {
    view: devices ? 'devices' : 'history',
    user,
    ...(devices ? {} : { kind, days }),
    cursor: navigation.cursor,
  }
  const state = useAsync(JSON.stringify([endpoint, query]), (signal) =>
    timeline(endpoint, query, signal),
  )
  const data = state.data
  return (
    <section className="ops" aria-label={tab + '详情'}>
      <div className="ops-controls">
        {!devices && (
          <label>
            统计范围
            <select
              className="input"
              value={days}
              onChange={(e) => {
                setDays(e.target.value)
              }}
            >
              {[1, 7, 30, 90].map((n) => (
                <option value={n} key={n}>
                  {n === 1 ? '今天' : '近 ' + n + ' 天'}
                </option>
              ))}
            </select>
          </label>
        )}
        {tab === '登录记录' && (
          <label>
            事件类型
            <select
              className="input"
              value={kind}
              onChange={(e) => {
                setKind(e.target.value)
              }}
            >
              {Object.entries(kinds).map(([k, v]) => (
                <option key={k} value={k}>
                  {v}
                </option>
              ))}
            </select>
          </label>
        )}
        <Button
          size="sm"
          disabled={state.refreshing || state.loading}
          onClick={() => (navigation.page === 1 ? void state.reload() : navigation.reset())}
        >
          刷新最新
        </Button>
      </div>
      <p className="form-help">
        {devices
          ? '按会话创建时间倒序。浏览器自报设备，网段可能属于代理。令牌签发仅反映信枢活动，不能判断业务在线状态。'
          : '按时间倒序，日期按 UTC+8 筛选。仅含信枢记录的事件，业务系统本地退出不一定上报。'}
      </p>
      {state.error ? (
        <ErrorNotice error={state.error} onRetry={state.reload} />
      ) : state.loading || state.refreshing || !data ? (
        <Loading />
      ) : (
        <>
          {!data.items.length && (
            <p role="status">{data.next ? '此批没有匹配记录，可继续向前查询。' : '暂无匹配记录'}</p>
          )}
          {data.items.map((item) =>
            'action' in item ? (
              <div key={item.id} className="ops-line">
                <div>
                  <strong className={item.action === 'login.password_failed' ? 'ops-warning' : ''}>
                    {item.action === 'session.create'
                      ? '登录成功'
                      : (auditActionLabel(item.action) ?? item.action)}
                  </strong>
                  {item.reason && <div>{item.reason}</div>}
                  {sessionActions.includes(item.action) && (
                    <small>会话 · {item.subject_id.slice(-8)}</small>
                  )}
                </div>
                <time dateTime={item.created_at}>{formatTime(item.created_at)}</time>
              </div>
            ) : (
              <DeviceCard key={item.id} item={item} revoke={revoke} />
            ),
          )}
          {(navigation.page > 1 || data.next) && (
            <div className="ops-controls">
              <Button size="sm" disabled={navigation.page === 1} onClick={navigation.previous}>
                较新记录
              </Button>
              <span>第 {navigation.page} 页</span>
              <Button
                size="sm"
                disabled={!navigation.canAdvance(data.next)}
                onClick={() => navigation.advance(data.next)}
              >
                更早记录
              </Button>
              {data.next && !navigation.canAdvance(data.next) && (
                <span role="alert">分页位置重复，请刷新列表。</span>
              )}
            </div>
          )}
        </>
      )}
    </section>
  )
}
