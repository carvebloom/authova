import { useState } from 'react'
import { Link } from 'react-router-dom'
import { apiFetch, ApiError } from '../../api/client'
import { useAppCapabilities } from '../../app/appContext'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { formatTime, formatUnixSeconds } from '../../shared/utils/format'
import { auditActionLabel } from '../audit/auditLabels'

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
  events: { id: string; action: string; reason?: string; created_at: string; actor_id: string }[]
  devices: {
    id: string
    device: string
    created: string
    methods: string[]
    valid: boolean
  }[]
  member?: { organization: string; role: string; status: string }
  projects?: { id: string; name: string; status: string }[]
  more_devices: boolean
  more_projects: boolean
  more_events: boolean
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
  const [status, setStatus] = useState(''),
    [from, setFrom] = useState(''),
    [to, setTo] = useState('')
  const [pages, page] = useState([''])
  const [selected, pick] = useState<string[]>([])
  const [notice, note] = useState('')
  function clear() {
    page([''])
    pick([])
    note('')
  }
  const cursor = pages.at(-1) ?? ''
  const state = useAsync(JSON.stringify([app.id, status, from, to, cursor]), () =>
    apiFetch<{ items: RecordRow[]; next: string }>(endpoint(app.id), {
      query: { view: 'users', cursor, status, from, to },
    }),
  )
  const rows = state.data?.items ?? []
  const chosen = rows.filter((u) => selected.includes(u.id))
  return (
    <section className="panel ops">
      <div className="ops-controls">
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
            <option value="">所有状态</option>
            <option value="active">启用</option>
            <option value="disabled">已禁用</option>
            <option value="deleted">已删除</option>
            <option value="quarantined">隔离</option>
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
            void state.reload()
          }}
        >
          刷新列表
        </Button>
      </div>
      <p className="form-help">
        注册日期按 UTC+8 筛选，每页最多 50 人。批量操作仅限当前页，同一批次全部成功才提交。
      </p>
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
                onClick={() =>
                  pick(
                    selected.length
                      ? []
                      : rows
                          .filter((u) => ['active', 'disabled'].includes(u.status))
                          .map((u) => u.id),
                  )
                }
              >
                {selected.length ? '清空选择' : '选择本页'}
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
              <div className="ops-controls">
                {canMutate && ['active', 'disabled'].includes(u.status) && (
                  <input
                    type="checkbox"
                    aria-label={'选择 ' + u.id}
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
                <Link className="table-link" to={'/apps/' + app.id + '/users/' + u.id}>
                  {u.name || '未命名'}
                  <small>{u.id}</small>
                </Link>
              </div>
              <span>{formatTime(u.created)}</span>
              <span>
                {statusLabel(u)} {u.appeal ? '· 待复核' : ''} {u.flag ? '· 风险' : ''}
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
            第 {pages.length} 页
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

export function UserHistory({ id, changed }: { id: string; changed: Reload }) {
  const { app } = useAppCapabilities()
  const data = useAsync(app.id + ':' + id, async () => {
    const d = await apiFetch<Detail>(endpoint(app.id), { query: { view: 'detail', user: id } })
    if (d.id !== id) throw new ApiError({ status: 502, detail: '账号不匹配' })
    return d
  })
  const [tab, setTab] = useState('安全')
  if (data.error) return <ErrorNotice error={data.error} onRetry={data.reload} />
  if (!data.data || data.refreshing) return <Loading />
  const d = data.data
  const events = d.events.filter(
    (e) =>
      tab === '审计' ||
      (tab === '登录记录'
        ? ['session.create', 'login.password_failed'].includes(e.action)
        : ['user.enable', 'user.disable', 'user.appeal', 'user.reject_appeal'].includes(e.action)),
  )
  return (
    <section className="panel ops">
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
      {tab === '设备' ? (
        <>
          <p className="form-help">设备类别来自浏览器声明，仅供参考。</p>
          {!d.devices.length && '暂无记录'}
          {d.devices.map((s) => (
            <div className="ops-line" key={s.id}>
              <div>
                {s.device || '未记录'} · {s.methods?.join(' / ')}
                <small>{s.id}</small>
              </div>
              <span>
                {formatTime(s.created)} · {s.valid ? '有效' : '已失效'}
              </span>
            </div>
          ))}
          {d.more_devices && '仅显示前 100 条'}
        </>
      ) : tab === '组织与项目' ? (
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
            <p className="form-help">近 90 天内保留的记录 {d.more_events ? '· 已截断' : ''}</p>
            {!events.length && '暂无匹配记录'}
            {events.map((e) => (
              <div className="ops-line" key={e.id}>
                <div>
                  {auditActionLabel(e.action) ?? e.action} · {e.reason || '—'}
                  <small>{e.actor_id}</small>
                </div>
                {formatTime(e.created_at)}
              </div>
            ))}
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
