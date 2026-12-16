import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch, ApiError } from '../../api/client'
import { DirectoryExport } from './DirectoryExport'
import { useAppContext, useAppCapabilities } from '../../app/appContext'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { formatTime, formatUnixSeconds } from '../../shared/utils/format'
import { SecurityTimeline } from './SecurityTimeline'

type RecordRow = {
  id: string
  name: string
  epoch: number
  revision: number
  status: string
  created: string
  until: number
  flag: boolean
  appeal: boolean
  reset: boolean
  mfa: boolean
  password: boolean
}
type Detail = RecordRow & {
  last?: string
  failures: number
  appeal_text: string
  active_count: number
  burst: boolean
  changed_device: boolean
  changed_network: boolean
  member?: { organization: string; role: string; status: string }
  projects?: { id: string; name: string; status: string }[]
  more_devices: boolean
  more_projects: boolean
}
const commands = {
  disable: '封禁',
  enable: '解除封禁',
  flag: '标记风险',
  clear_flag: '解除标记',
  signout: '强制全部下线',
  reset_password: '要求重置密码',
  appeal: '登记申诉',
  reject_appeal: '驳回申诉',
}
type Command = keyof typeof commands
const endpoint = (app: string) => '/apps/' + encodeURIComponent(app) + '/operations'
type Reload = () => Promise<unknown>
function Actions({ rows, refresh }: { rows: RecordRow[]; refresh: Reload }) {
  const { app, canMutate } = useAppCapabilities()
  const [action, choose] = useState<Command | null>(null)
  const [duration, setDuration] = useState('24')
  const [custom, setCustom] = useState('')
  if (!canMutate || !rows.length) return null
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
  const timed = action === 'disable'
  const confirm = action ? commands[action] : ''
  return (
    <div className="ops-controls">
      {allowed.map((k) => (
        <Button key={k} size="sm" onClick={() => choose(k)}>
          {commands[k]}
        </Button>
      ))}
      {action && (
        <ReasonDialog
          open
          title={confirm + ' · ' + rows.length + ' 个账号'}
          confirmLabel={'确认' + confirm}
          danger={action !== 'enable'}
          description={
            action === 'reset_password'
              ? '将撤销会话并阻止密码登录。请先确认用户可通过已验证渠道找回密码，其他认证方式仍按策略生效。'
              : action === 'disable' || action === 'signout'
                ? '立即撤销信枢会话。业务本地会话和离线令牌可能持续至过期。'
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
            const ack = await apiFetch<{ changed: number }>(endpoint(app.id), {
              method: 'POST',
              body: {
                action,
                reason,
                until,
                targets: rows.map(({ id, epoch, revision }) => ({ id, epoch, revision })),
              },
            })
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

export function UserDirectory({ changed }: { changed: Reload }) {
  const { app, canMutate } = useAppCapabilities()
  const { directory } = useAppContext()
  const initial = directory?.value
  const [status, setStatus] = useState(initial?.status ?? '')
  const [from, setFrom] = useState(initial?.from ?? '')
  const [to, setTo] = useState(initial?.to ?? '')
  const [limit, setLimit] = useState(initial?.limit ?? 50)
  const [pages, page] = useState(initial?.pages ?? [''])
  const [selected, pick] = useState<string[]>([])
  const [notice, note] = useState('')
  function clear() {
    page([''])
    pick([])
    note('')
  }
  const cursor = pages.at(-1) ?? ''
  const state = useAsync(JSON.stringify([app.id, status, from, to, cursor, limit]), (signal) =>
    apiFetch<{ items: RecordRow[]; next: string }>(endpoint(app.id), {
      signal,
      query: { view: 'users', cursor, status, from, to, limit },
    }),
  )
  const rows = state.data?.items ?? []
  const eligible = rows.filter((u) => ['active', 'disabled'].includes(u.status))
  const chosen = rows.filter((u) => selected.includes(u.id))
  return (
    <section className="panel ops">
      <div className="ops-controls directory-filters">
        <label>
          账号状态
          <select
            className="input"
            value={status}
            onChange={(e) => {
              clear()
              setStatus(e.target.value)
            }}
          >
            <option value="">全部账号</option>
            <option value="active">启用</option>
            <option value="disabled">已禁用</option>
            <option value="deleted">已删除</option>
            <option value="quarantined">隔离</option>
            <optgroup label="待处理">
              <option value="risk">已标记风险</option>
              <option value="appeal">待复核申诉</option>
            </optgroup>
            <optgroup label="多因素认证">
              <option value="mfa">已绑定 MFA</option>
              <option value="no_mfa">未绑定 MFA</option>
            </optgroup>
          </select>
        </label>
        <label>
          注册起日
          <input
            className="input"
            type="date"
            value={from}
            max={to}
            onChange={(e) => {
              clear()
              setFrom(e.target.value)
            }}
          />
        </label>
        <label>
          注册止日
          <input
            className="input"
            type="date"
            value={to}
            min={from}
            onChange={(e) => {
              clear()
              setTo(e.target.value)
            }}
          />
        </label>
        <label>
          每页人数
          <select
            className="input"
            value={limit}
            onChange={(e) => {
              clear()
              setLimit(Number(e.target.value))
            }}
          >
            {[20, 50, 100].map((n) => (
              <option value={n} key={n}>
                {n} 人
              </option>
            ))}
          </select>
        </label>
        <Button
          onClick={() => {
            clear()
            setFrom('')
            setTo('')
            setStatus('')
          }}
        >
          重置条件
        </Button>
        <Button
          disabled={state.loading || state.refreshing}
          onClick={() => {
            clear()
            if (pages.length === 1) void state.reload()
          }}
        >
          刷新列表
        </Button>
      </div>
      <p className="form-help">
        按注册时间从新到旧排列，日期按 UTC+8 筛选。每批最多 50 人，翻页或更改条件会清空选择。
      </p>
      {rows.length > 0 && !state.error && (
        <DirectoryExport
          key={JSON.stringify([app.id, status, from, to])}
          path={endpoint(app.id)}
          status={status}
          from={from}
          to={to}
        />
      )}
      {notice && <p role="status">{notice}</p>}
      {state.loading || state.refreshing ? (
        <Loading />
      ) : state.error ? (
        <ErrorNotice error={state.error} onRetry={state.reload} />
      ) : (
        <>
          {canMutate && (
            <div className="ops-controls">
              <Button
                size="sm"
                disabled={!eligible.length}
                onClick={() => pick(selected.length ? [] : eligible.slice(0, 50).map((u) => u.id))}
              >
                {selected.length ? '清空选择' : eligible.length > 50 ? '选择前 50 人' : '选择本页'}
              </Button>
              已选 {chosen.length} 人
              <Actions
                rows={chosen}
                refresh={async () => {
                  pick([])
                  const [loaded] = await Promise.all([state.reload(), changed()])
                  note(loaded ? '本页已重新读取，请核对最新状态。' : '读取失败，请刷新后核对。')
                }}
              />
            </div>
          )}
          {!rows.length && <p>没有符合条件的账号</p>}
          {rows.map((u) => (
            <div className="ops-line" key={u.id}>
              <div className="ops-controls directory-identity">
                {canMutate && ['active', 'disabled'].includes(u.status) && (
                  <input
                    type="checkbox"
                    aria-label={'选择 ' + u.id}
                    disabled={selected.length >= 50 && !selected.includes(u.id)}
                    checked={selected.includes(u.id)}
                    onChange={(e) =>
                      pick(
                        e.target.checked
                          ? [...selected, u.id]
                          : selected.filter((id) => id !== u.id),
                      )
                    }
                  />
                )}
                <Link
                  className="table-link"
                  onClick={() => directory?.save({ status, from, to, limit, pages })}
                  to={'/apps/' + app.id + '/users/' + u.id}
                >
                  {u.name || '未命名'}
                  <small>{u.id}</small>
                </Link>
              </div>
              <span>{formatTime(u.created)}</span>
              <span>
                {statusLabel(u)} · {u.mfa ? '已绑定 MFA' : '未绑定 MFA'}{' '}
                {u.appeal ? '· 待复核' : ''} {u.flag ? '· 风险' : ''}
              </span>
            </div>
          ))}
          <div className="ops-controls">
            <Button
              disabled={pages.length === 1}
              onClick={() => {
                page(pages.slice(0, -1))
                pick([])
              }}
            >
              上一页
            </Button>
            <span role="status">
              第 {pages.length} 页 · {rows.length} 人
            </span>
            <Button
              disabled={!state.data?.next}
              onClick={() => {
                page([...pages, state.data!.next])
                pick([])
              }}
            >
              下一页
            </Button>
          </div>
        </>
      )}
    </section>
  )
}
function statusLabel(u: RecordRow) {
  if (u.status === 'disabled') return u.until ? '禁用至 ' + formatUnixSeconds(u.until) : '永久禁用'
  return (
    ({ active: '启用', deleted: '已删除', quarantined: '恢复隔离' } as Record<string, string>)[
      u.status
    ] ?? '未知'
  )
}

export function UserHistory({
  id,
  changed,
  generation,
  revoke,
}: {
  id: string
  changed: Reload
  generation: number
  revoke?: (id: string) => void
}) {
  const { app } = useAppCapabilities()
  const data = useAsync(app.id + ':' + id + ':' + generation, async () => {
    const d = await apiFetch<Detail>(endpoint(app.id), { query: { view: 'detail', user: id } })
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
          {d.more_projects && '仅核对前 100 个客户端'}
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
        rows={[d]}
        refresh={async () => {
          await Promise.all([data.reload(), changed()])
        }}
      />
    </section>
  )
}
