import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { useAppCapabilities } from '../../app/appContext'

type Policy = { hours: number; limit: number; overflow: string }
type Settings = { version: number; policy: Policy }
export function SessionPolicy() {
  const [open, toggle] = useState(false)
  const { app, canManageLoginPolicy } = useAppCapabilities()
  if (!canManageLoginPolicy) return null
  return (
    <section className="panel ops">
      <div className="ops-controls">
        <h3 className="section-title">多端登录与会话</h3>
        <Button size="sm" aria-expanded={open} onClick={() => toggle(!open)}>
          {open ? '收起策略' : '查看会话策略'}
        </Button>
      </div>
      <p className="form-help">
        按本应用内的单个用户限制同时有效的信枢会话，同一设备多次登录也可能产生多个会话。
      </p>
      {open && (
        <PolicyEditor
          key={app.id}
          path={'/apps/' + encodeURIComponent(app.id) + '/operations?view=sessions'}
        />
      )}
    </section>
  )
}
function PolicyEditor({ path }: { path: string }) {
  const { reloadApp } = useAppCapabilities()
  const state = useAsync(path, () => apiFetch<Settings>(path))
  const [draft, set] = useState<Policy | null>(null)
  const [confirm, show] = useState(false)
  const [notice, notify] = useState('')
  const [unknown, freeze] = useState(false)
  if (state.error) return <ErrorNotice error={state.error} onRetry={state.reload} />
  if (!state.data || state.refreshing) return <Loading />
  const { version, policy } = state.data
  const current = draft ?? policy
  const valid =
    Number.isInteger(current.limit) &&
    current.limit >= 0 &&
    current.limit <= 50 &&
    Number.isInteger(current.hours) &&
    current.hours >= 1 &&
    current.hours <= 720
  const change = (next: Partial<Policy>) => {
    set({ ...current, ...next })
    notify('')
  }
  const reread = async () => {
    set(null)
    show(false)
    const ok = await state.reload()
    if (ok) freeze(false)
    return ok
  }
  return (
    <>
      <div className="ops-controls">
        <label>
          同时有效会话上限
          <input
            className="input"
            type="number"
            min="0"
            max="50"
            value={Number.isNaN(current.limit) ? '' : current.limit}
            onChange={(e) => {
              const limit = e.target.valueAsNumber
              change({ limit, overflow: limit === 0 ? 'reject' : current.overflow })
            }}
          />
        </label>
        <label>
          达到上限时
          <select
            className="input"
            disabled={!current.limit}
            value={current.overflow}
            onChange={(e) => change({ overflow: e.target.value })}
          >
            <option value="reject">拒绝新登录</option>
            <option value="oldest">让最早的会话下线</option>
          </select>
        </label>
        <label>
          会话有效期（小时）
          <input
            className="input"
            type="number"
            min="1"
            max="720"
            value={Number.isNaN(current.hours) ? '' : current.hours}
            onChange={(e) => change({ hours: e.target.valueAsNumber })}
          />
        </label>
      </div>
      <p className={valid ? 'form-help' : 'ops-warning'}>
        上限 0 表示不限，1 表示单会话，最大 50。有效期为 1 至 720
        个整小时。新策略从下次登录开始执行，不重写旧会话的到期时间。
      </p>
      {current.limit > 0 && current.overflow === 'oldest' && (
        <p className="ops-warning">
          降低上限后，下次登录可能同时撤销多条旧会话。业务系统本地会话仍有自己的有效期。
        </p>
      )}
      <div className="ops-controls">
        <Button
          disabled={
            !valid ||
            !draft ||
            unknown ||
            Object.keys(policy).every(
              (k) => policy[k as keyof Policy] === current[k as keyof Policy],
            )
          }
          onClick={() => show(true)}
        >
          保存会话策略
        </Button>
        <Button variant="secondary" onClick={reread}>
          重新读取
        </Button>
      </div>
      {notice && <p role="status">{notice}</p>}
      <ReasonDialog
        open={confirm}
        title="确认更新会话策略"
        confirmLabel="确认更新"
        description={`每个用户${current.limit ? '最多 ' + current.limit + ' 个有效会话，达到上限时' + (current.overflow === 'oldest' ? '撤销最早的会话' : '拒绝新登录') : '不限会话数量'}，有效期 ${current.hours} 小时。`}
        onClose={() => show(false)}
        frozen={unknown}
        onUnknown={() => {
          freeze(true)
          notify('提交结果未知，请重新读取。')
        }}
        onReconcile={reread}
        onSubmit={async (reason) => {
          const ack = await apiFetch<Settings>(path, {
            method: 'POST',
            body: { version, ...current, reason },
          })
          if (
            ack?.version !== version + 1 ||
            ack.policy?.hours !== current.hours ||
            ack.policy.limit !== current.limit ||
            ack.policy.overflow !== current.overflow
          )
            throw new ApiError({ status: 0, detail: '返回策略不匹配，请重新读取。' })
          show(false)
          set(null)
          const ok = await state.reload()
          if (ok) notify('已保存会话策略。')
          await reloadApp()
        }}
      />
    </>
  )
}
