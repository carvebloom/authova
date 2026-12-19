import { useEffect, useState } from 'react'
import { readRule, saveRule, isTemporary, type Profile } from '../../api/governance'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { formatUnixSeconds } from '../../shared/utils/format'

const profiles: Record<Profile, string> = {
  default: '按原角色执行',
  strict: '双人复核',
  readonly: '只读',
  support: '申诉处理',
  security: '风险处置',
}
export function RulePanel({ path }: { path: string }) {
  const [id, bind] = useState('')
  const [search, edit] = useState('')
  return (
    <section className="panel ops">
      <h3>操作保护</h3>
      <Policy path={path} principal="" />
      <details>
        <summary>限制应用管理员的操作权限</summary>
        <p>
          仅对现有应用管理员收窄写权限。申诉处理仅可登记和驳回申诉，风险处置仅可标记风险、解除标记、强制下线和封禁。临时权限到期后只读，需手动恢复。
        </p>
        <form
          className="ops-controls"
          onSubmit={(e) => {
            e.preventDefault()
            bind(search.trim())
          }}
        >
          <input
            className="input"
            aria-label="应用管理员用户 ID"
            placeholder="应用管理员用户 ID"
            required
            pattern="[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}"
            value={search}
            onChange={(e) => {
              bind('')
              edit(e.target.value)
            }}
          />
          <Button type="submit">读取限制</Button>
        </form>
        {id && <Policy key={id} path={path} principal={id} />}
      </details>
    </section>
  )
}

function Policy({ path, principal }: { path: string; principal: string }) {
  const state = useAsync(path + '#' + principal, (signal) => readRule(path, principal, signal))
  const [change, set] = useState<Profile | ''>('')
  const [hours, period] = useState(24)
  const [notice, note] = useState('')
  const rule = state.data
  if (state.error && change) set('')
  if (state.error) return <ErrorNotice error={state.error} onRetry={state.reload} />
  if (!rule) return <Loading />
  const strict = rule.profile === 'strict'
  return (
    <div className="ops">
      <div className="ops-controls">
        {rule.expires > 0 ? (
          <TemporaryPolicy expires={rule.expires} profile={rule.profile} />
        ) : (
          <strong>
            {principal ? '当前限制' : '高风险操作'} · {profiles[rule.profile]}
          </strong>
        )}
        {principal ? (
          <>
            {(['readonly', 'support', 'security', 'default'] as const).map((k) => (
              <Button
                disabled={state.refreshing}
                size="sm"
                key={k}
                onClick={() => {
                  period(24)
                  set(k)
                }}
              >
                {profiles[k]}
              </Button>
            ))}
          </>
        ) : (
          <Button disabled={state.refreshing} onClick={() => set(strict ? 'default' : 'strict')}>
            {strict ? '关闭双人复核' : '开启双人复核'}
          </Button>
        )}
      </div>
      {!principal && (
        <p className="form-help">
          启用后，封禁、解封、要求重置密码、解除风险标记及批量操作须经另一位所有者复核。风险账号登录须完成多因素认证，未绑定者会被阻止。请先确认有另一位所有者可以审批。
        </p>
      )}
      {notice && <p role="status">{notice}</p>}
      {change && (
        <ReasonDialog
          open
          title={'切换至' + profiles[change]}
          confirmLabel="保存策略"
          danger
          description={'当前配置：' + profiles[rule.profile] + ' → 新配置：' + profiles[change]}
          summary={
            principal ? (
              <>
                <p>目标 ID · {principal}</p>
                {isTemporary(change) && (
                  <label>
                    有效时长
                    <select
                      className="input"
                      value={hours}
                      onChange={(e) => period(Number(e.target.value))}
                    >
                      {[1, 6, 24, 168, 720].map((n) => (
                        <option value={n} key={n}>
                          {n < 24 ? n + ' 小时' : n / 24 + ' 天'}
                        </option>
                      ))}
                    </select>
                  </label>
                )}
              </>
            ) : (
              <p>策略对当前应用后续操作生效。已提交的申请仍须复核或取消。</p>
            )
          }
          onClose={() => set('')}
          discardOnReconcile
          onReconcile={state.reload}
          onSubmit={async (reason) => {
            await saveRule(path, rule, principal, change, hours, reason)
            set('')
            note('已保存，请核对新策略。')
            await state.reload()
          }}
        />
      )}
    </div>
  )
}

function TemporaryPolicy({ expires, profile }: { expires: number; profile: Profile }) {
  const [now, tick] = useState(() => Math.floor(Date.now() / 1000))
  const remaining = expires - now
  useEffect(() => {
    if (remaining <= 0) return
    const timer = setTimeout(
      () => tick(Math.floor(Date.now() / 1000)),
      Math.min(remaining, 60) * 1000,
    )
    return () => clearTimeout(timer)
  }, [remaining])
  const label =
    remaining <= 0
      ? '已过期，当前只读'
      : remaining < 60
        ? '剩余不足 1 分钟'
        : '剩余 ' + remainingTime(remaining)
  return (
    <>
      <strong>当前限制 · {remaining <= 0 ? '只读' : profiles[profile]}</strong>
      <small>
        {profiles[profile]} · {label} · 到期时间 {formatUnixSeconds(expires)}
      </small>
    </>
  )
}

function remainingTime(seconds: number) {
  const total = Math.ceil(seconds / 60)
  const parts = [Math.floor(total / 1440), Math.floor(total / 60) % 24, total % 60]
  return parts
    .map((n, i) => (n ? n + [' 天', ' 小时', ' 分钟'][i]! : null))
    .filter(Boolean)
    .join(' ')
}
