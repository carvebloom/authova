import { useState } from 'react'
import { apiFetch, ApiError } from '../../api/client'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { useAsync } from '../../shared/hooks/useAsync'
import { formatUnixSeconds } from '../../shared/utils/format'

type Rule = { principal: string; revision: number; profile: string; expires: number }
const profiles: Record<string, string> = {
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
            pattern="[0-9a-f\-]{36}"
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
  const state = useAsync(path + '#' + principal, (signal) =>
    apiFetch<Rule>(path, { signal, query: { view: 'rule', principal } }),
  )
  const [change, set] = useState('')
  const [hours, period] = useState(24)
  const [notice, note] = useState('')
  const rule = state.data
  if (state.error) return <ErrorNotice error={state.error} onRetry={state.reload} />
  if (!rule) return <Loading />
  const strict = rule.profile === 'strict'
  return (
    <div className="ops">
      <div className="ops-controls">
        <strong>
          {principal ? '当前限制' : '高风险操作'} · {profiles[rule.profile]}
        </strong>
        {rule.expires > 0 && <small>{'到期后只读 · ' + formatUnixSeconds(rule.expires)}</small>}
        {principal ? (
          <>
            {['readonly', 'support', 'security', 'default'].map((k) => (
              <Button disabled={state.refreshing} size="sm" key={k} onClick={() => set(k)}>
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
          summary={
            principal ? (
              <>
                <p>目标 ID · {principal}</p>
                {['support', 'security'].includes(change) && (
                  <label>
                    有效时长
                    <select
                      className="input"
                      value={hours}
                      onChange={(e) => period(Number(e.target.value))}
                    >
                      {[1, 6, 24, 168, 720].map((n) => (
                        <option value={n} key={n}>
                          {n} 小时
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
          onReconcile={state.reload}
          onSubmit={async (reason) => {
            const result = await apiFetch<Rule>(path, {
              method: 'POST',
              query: { view: 'rule' },
              body: {
                principal,
                profile: change,
                expires: ['support', 'security'].includes(change)
                  ? Math.floor(Date.now() / 1000) + hours * 3600
                  : 0,
                revision: rule.revision,
                reason,
              },
            })
            if (
              result?.revision !== rule.revision + 1 ||
              result.profile !== change ||
              result.principal !== principal
            )
              throw new ApiError({ status: 0, code: 'outcome_unknown', detail: '保存结果未核实。' })
            set('')
            note('已保存，请核对新策略。')
            await state.reload()
          }}
        />
      )}
    </div>
  )
}
