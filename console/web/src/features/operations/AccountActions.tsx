import type { useOperationAccess } from './useOperationAccess'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { type RecordRow, commands, type Command, endpoint, type Reload } from './accountTypes'

export function Actions({
  rows,
  refresh,
  access,
}: {
  access: ReturnType<typeof useOperationAccess>
  rows: RecordRow[]
  refresh: Reload
}) {
  const { app, canMutate } = useAppCapabilities()
  const [action, choose] = useState<Command | null>(null)
  const [pending, submitted] = useState(false)
  const [duration, setDuration] = useState('24')
  const [custom, setCustom] = useState('')
  if (!canMutate) return null
  if (pending)
    return (
      <span role="status">
        已提交复核，尚未执行。请在用户页「复核与报表」查看。
        <Button size="sm" onClick={() => submitted(false)}>
          知道了
        </Button>
      </span>
    )
  if (!rows.length) return null
  if (access.error) return <ErrorNotice error={access.error} onRetry={access.reload} />
  const rights = access.data
  if (!rights) return null
  const active = rows.every((u) => u.status === 'active')
  const disabled = rows.every((u) => u.status === 'disabled')
  if (!active && !disabled) return <p>请选择同一种可操作状态的账号。</p>
  const allowed: Command[] = active ? ['disable', 'signout'] : ['enable']
  if (rows.every((u) => !u.flag)) allowed.push('flag')
  if (rows.every((u) => u.flag)) allowed.push('clear_flag')
  if (rows.length === 1) {
    const u = rows[0]!
    if (disabled) allowed.push(u.appeal ? 'reject_appeal' : 'appeal')
    if (active && u.password && !u.reset) allowed.push('reset_password')
  }
  const requiresReview =
    rights.review &&
    (rows.length > 1 ||
      (!!action && ['disable', 'enable', 'reset_password', 'clear_flag'].includes(action)))
  const timed = action === 'disable'
  const confirm = action ? commands[action] : ''
  return (
    <div className="ops-controls">
      {allowed
        .filter((k) => rights.actions.includes(k))
        .map((k) => (
          <Button key={k} size="sm" onClick={() => choose(k)}>
            {commands[k]}
          </Button>
        ))}
      {action && (
        <ReasonDialog
          open
          title={(requiresReview ? '申请' : '') + confirm + ' · ' + rows.length + ' 个账号'}
          confirmLabel={requiresReview ? '提交复核' : '确认' + confirm}
          danger={action !== 'enable'}
          description={
            action === 'reset_password'
              ? '将撤销会话并阻止密码登录。请先确认用户可通过已验证渠道找回密码，其他认证方式仍按策略生效。'
              : action === 'disable' || action === 'signout'
                ? '执行时撤销信枢会话。业务本地会话和离线令牌可能持续至过期。'
                : action === 'enable'
                  ? '旧会话不会恢复，待处理申诉将一并关闭。'
                  : '操作原因将写入审计，请勿填写敏感信息。'
          }
          summary={
            <>
              <div className="ops-targets">
                {rows.map((u) => (
                  <div key={u.id}>
                    <bdi>{u.name}</bdi> · <code>{u.id}</code>
                  </div>
                ))}
              </div>
              {timed && (
                <label>
                  封禁期限
                  <select
                    className="input"
                    value={duration}
                    onChange={(e) => setDuration(e.target.value)}
                  >
                    {Object.entries({
                      1: '1 小时',
                      24: '24 小时',
                      168: '7 天',
                      720: '30 天',
                      0: '永久',
                      custom: '自定义时间',
                    }).map(([key, label]) => (
                      <option key={key} value={key}>
                        {label}
                      </option>
                    ))}
                  </select>
                </label>
              )}
              {timed && duration === 'custom' && (
                <label>
                  到期时间（本地时间，一年内）
                  <input
                    required
                    className="input"
                    type="datetime-local"
                    value={custom}
                    onChange={(e) => setCustom(e.target.value)}
                  />
                </label>
              )}
            </>
          }
          onClose={() => choose(null)}
          onReconcile={async () => {
            await refresh()
            choose(null)
          }}
          onSubmit={async (reason) => {
            const until =
              timed && duration !== '0'
                ? Math.floor(
                    (duration === 'custom'
                      ? Date.parse(custom)
                      : Date.now() + Number(duration) * 3600000) / 1000,
                  )
                : 0
            if (!Number.isSafeInteger(until) || (until !== 0 && until <= Date.now() / 1000))
              throw new ApiError({ status: 400, detail: '请选择未来的到期时间。' })
            const ack = await apiFetch<{ changed: number; pending?: string }>(endpoint(app.id), {
              method: 'POST',
              body: {
                action,
                reason,
                until,
                targets: rows.map(({ id, epoch, revision }) => ({ id, epoch, revision })),
              },
            })
            if (ack?.pending && ack.changed === 0) {
              choose(null)
              submitted(true)
              return
            }
            if (ack?.changed !== rows.length)
              throw new ApiError({
                status: 0,
                code: 'outcome_unknown',
                detail: '修改结果未核实，请刷新。',
              })
            choose(null)
            await refresh()
          }}
        />
      )}
    </div>
  )
}
