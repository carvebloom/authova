import { useState, useRef, type FormEvent } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useSession } from '../session/useSession'
import { useProtection } from '../../app/protectionState'
import { ApiError } from '../../api/client'
import { listUsers, listClients } from '../../api/endpoints'
import * as directory from '../../api/organizations'
import type { Organization, Member, Role } from '../../api/organizations'
import { useAsync } from '../../shared/hooks/useAsync'
import { usePagedList, type PagedListState } from '../../shared/hooks/usePagedList'
import { randomIdempotencyKey, isReplayWindowOpen } from '../../shared/utils/idempotency'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { Loading, EmptyState } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { LoadMore } from '../../shared/components/LoadMore'
import { TextField, TextAreaField } from '../../shared/components/Field'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { Dialog } from '../../shared/components/Dialog'

const roles = { member: '成员', admin: '组织管理员', owner: '组织所有者' }
export function OrganizationsPage() {
  const { orgId } = useParams()
  const { canManageOperators } = useSession()
  if (!canManageOperators) return <EmptyState title="仅平台所有者可以管理团队组织" />
  return orgId ? <Detail key={orgId} id={orgId} /> : <Directory />
}

function Pagination<T>({ list }: { list: PagedListState<T> }) {
  if (list.loading) return <Loading />
  if (list.error) return <ErrorNotice error={list.error} onRetry={list.reload} />
  return (
    <>
      {list.loadMoreError && <ErrorNotice error={list.loadMoreError} />}
      <LoadMore
        nextCursor={list.nextCursor}
        loading={list.loadingMore}
        onLoadMore={list.loadMore}
      />
    </>
  )
}

function Directory() {
  const list = usePagedList('organizations', directory.listOrganizations)
  const [open, setOpen] = useState(false)
  const [created, setCreated] = useState<Organization | null>(null)
  return (
    <section className="org-page">
      <PageHeader
        title="团队组织"
        sub="统一团队身份，分开管理各个项目的登录权限。"
        actions={
          <Button variant="primary" icon="plus" onClick={() => setOpen(true)}>
            创建组织
          </Button>
        }
      />
      {created && (
        <p role="status" className="notice notice-ok">
          <Link to={'/organizations/' + created.id}>继续设置 {created.name} 的首位所有者 →</Link>
        </p>
      )}
      {!list.loading && !list.error && !list.items.length && (
        <EmptyState
          title="还没有组织"
          hint="创建后将获得独立身份域。现有应用的用户不会自动加入。"
        />
      )}
      {list.items.map((org) => (
        <Link className="panel org-row" key={org.id} to={'/organizations/' + org.id}>
          <span>
            <strong>{org.name}</strong>
            <small>{org.slug}</small>
          </span>
          <StatusBadge status={org.status} />
        </Link>
      ))}
      <Pagination list={list} />
      {open && (
        <Create
          onClose={() => {
            setOpen(false)
            void list.reload()
          }}
          done={(org) => {
            setCreated(org)
            setOpen(false)
            void list.reload()
          }}
        />
      )}
    </section>
  )
}

function Create({ onClose, done }: { onClose: () => void; done: (org: Organization) => void }) {
  const [name, setName] = useState('')
  const [slug, setSlug] = useState('')
  const [reason, setReason] = useState('')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<ApiError | null>(null)
  const [uncertain, setUncertain] = useState(false)
  const pending = useRef(false)
  const [retry, setRetry] = useState<{ at: number; key: string } | null>(null)
  useProtection(busy || uncertain)
  async function submit(event: FormEvent) {
    event.preventDefault()
    if (pending.current) return
    if (
      new TextEncoder().encode(name.trim()).length > 200 ||
      !name.trim() ||
      !reason.trim() ||
      new TextEncoder().encode(reason.trim()).length > 500
    ) {
      setError(
        new ApiError({
          status: 400,
          title: '请检查组织名称和操作原因',
          detail: '两项均不能为空，名称最多 200 字节，原因最多 500 字节。',
        }),
      )
      return
    }
    const attempt = retry ?? { at: Date.now(), key: randomIdempotencyKey() }
    if (!isReplayWindowOpen(attempt.at)) {
      setError(new ApiError({ status: 409, detail: '已超出核对窗口，请返回目录刷新。' }))
      return
    }
    pending.current = true
    setBusy(true)
    try {
      done(
        await directory.createOrganization(
          { name: name.trim(), slug, reason: reason.trim() },
          attempt.key,
        ),
      )
    } catch (err) {
      const problem = err instanceof ApiError ? err : new ApiError({ status: 0 })
      setError(problem)
      if (problem.isOutcomeUnknown || problem.status >= 500) {
        setRetry(attempt)
        setUncertain(true)
      }
    } finally {
      pending.current = false
      setBusy(false)
    }
  }
  return (
    <Dialog open title="创建团队组织" dismissible={!busy && !uncertain} onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <p>创建独立身份域后，需明确添加普通用户为所有者才能启用。</p>
        <fieldset className="submission-fields" disabled={busy || uncertain}>
          <TextField
            label="组织名称"
            value={name}
            onChange={(event) => setName(event.target.value)}
            required
          />
          <TextField
            label="组织标识"
            value={slug}
            pattern="[a-z][a-z0-9\x2D]{1,62}"
            hint="2–63 位，以小写字母开头，可含数字和连字符。"
            onChange={(event) => setSlug(event.target.value)}
            required
          />
          <TextAreaField
            label="操作原因"
            required
            value={reason}
            onChange={(event) => setReason(event.target.value)}
          />
        </fieldset>
        <ErrorNotice error={error} />
        {uncertain && (
          <p role="alert">结果未知。仅用原请求核对，或关闭后在目录中查证。不要重新创建。</p>
        )}
        <div className="dialog-actions">
          <Button type="button" disabled={busy} onClick={onClose}>
            {uncertain ? '返回目录核对' : '取消'}
          </Button>
          <Button type="submit" variant="primary" loading={busy}>
            {uncertain ? '原键核对' : '创建'}
          </Button>
        </div>
      </form>
    </Dialog>
  )
}

function Detail({ id }: { id: string }) {
  const info = useAsync(id, () => directory.getOrganization(id))
  const [confirm, setConfirm] = useState(false)
  if (info.loading) return <Loading />
  if (info.error || !info.data) return <ErrorNotice error={info.error} onRetry={info.reload} />
  const { organization: org, app } = info.data
  const active = org.status === 'active'
  return (
    <section className="org-page">
      <Link to="/organizations">← 团队组织</Link>
      <PageHeader
        title={org.name}
        sub={<StatusBadge status={org.status} />}
        actions={
          <Button
            disabled={info.refreshing}
            variant={active ? 'danger' : 'primary'}
            onClick={() => setConfirm(true)}
          >
            {active ? '停用组织' : '启用组织'}
          </Button>
        }
      />
      <section className="panel">
        <h2 className="panel-title">身份域 · {app.name}</h2>
        <p className="mono">{app.issuer}</p>
        <p>
          先在身份域中确认普通用户，添加首位所有者并启用组织，再按客户端开放登录。组织角色不授予业务系统权限。
        </p>
        <div className="page-actions">
          <Link to={'/apps/' + app.id + '/users'}>身份域用户</Link>
          <Link to={'/apps/' + app.id + '/clients'}>客户端</Link>
          <Link to={'/apps/' + app.id + '/audit'}>审计日志</Link>
        </div>
      </section>
      <Members org={org} />
      <ReasonDialog
        open={confirm}
        title={(active ? '停用' : '启用') + org.name}
        description={
          active
            ? '后续组织登录将被拒绝；已签发的离线令牌和下游本地会话可能持续至到期。'
            : '至少需要一位有效所有者。已有的有效准入将生效。'
        }
        confirmLabel="确认变更"
        danger={active}
        onClose={() => setConfirm(false)}
        onReconcile={async () => {
          if (await info.reload()) setConfirm(false)
          return false
        }}
        onSubmit={async (reason) => {
          await directory.changeStatus(org, active ? 'disabled' : 'active', reason)
          void info.reload()
        }}
      />
    </section>
  )
}

function Members({ org }: { org: Organization }) {
  const list = usePagedList(org.id, (cursor) => directory.listMembers(org, cursor))
  const [selected, setSelected] = useState<Member | null>(null)
  const [adding, setAdding] = useState(false)
  const [access, setAccess] = useState<Member | null>(null)
  const close = () => {
    setSelected(null)
    setAdding(false)
  }
  return (
    <>
      <PageHeader
        level={2}
        title="成员与准入"
        actions={<Button onClick={() => setAdding(true)}>添加成员</Button>}
      />
      {list.items.length === 0 && !list.loading && !list.error && (
        <EmptyState title="暂无成员" hint="只有明确指定的成员才能获得项目准入。" />
      )}
      {list.items.map((person) => (
        <div key={person.id} className="panel org-row">
          <span>
            <Link to={'/apps/' + org.identity_app_id + '/users/' + person.user_id}>
              {person.user_id}
            </Link>
            <small>
              {roles[person.role as Role] ?? person.role} · <StatusBadge status={person.status} />
            </small>
          </span>
          <div className="page-actions">
            <Button onClick={() => setSelected(person)}>管理成员</Button>
            <Button onClick={() => setAccess(person)}>项目准入</Button>
          </div>
        </div>
      ))}
      <Pagination list={list} />
      {(adding || selected) && (
        <MemberEditor org={org} person={selected} close={close} refresh={list.reload} />
      )}
      {access && <Access org={org} person={access} close={() => setAccess(null)} />}
    </>
  )
}

function MemberEditor({
  org,
  person,
  close,
  refresh,
}: {
  org: Organization
  person: Member | null
  close: () => void
  refresh: () => Promise<boolean>
}) {
  const users = usePagedList(
    org.identity_app_id,
    (cursor) => listUsers(org.identity_app_id, { cursor, limit: 20 }),
    !person,
  )
  const [user, setUser] = useState(person?.user_id ?? '')
  const [role, setRole] = useState<Role>((person?.role as Role) ?? 'member')
  const [enabled, setEnabled] = useState(person?.status !== 'disabled')
  const [confirm, setConfirm] = useState(false)
  if (confirm)
    return (
      <ReasonDialog
        open
        title={enabled ? '确认成员权限' : '停用成员'}
        danger={!enabled || role === 'owner'}
        description={
          org.name +
          ' · ' +
          user +
          ' · ' +
          roles[role] +
          (enabled ? '。启用成员会恢复其尚有效的项目准入。' : '。下游现有会话可能持续至到期。')
        }
        confirmLabel="确认保存"
        onClose={() => setConfirm(false)}
        onReconcile={async () => {
          if (await refresh()) close()
          return false
        }}
        onSubmit={async (reason) => {
          await directory.saveMember(org, user, {
            role,
            status: enabled ? 'active' : 'disabled',
            reason,
            config_version: person?.config_version ?? 0,
          })
          void refresh()
          close()
        }}
      />
    )
  return (
    <Dialog open title={person ? '管理成员' : '添加成员'} onClose={close}>
      <div className="form">
        {person ? (
          <p className="mono">{user}</p>
        ) : (
          <>
            <label>
              选择身份域内的普通用户
              <select
                className="input"
                value={user}
                onChange={(event) => setUser(event.target.value)}
              >
                <option value="">请选择</option>
                {users.items
                  .filter((item) => item.app_id === org.identity_app_id && item.status === 'active')
                  .map((item) => (
                    <option key={item.id} value={item.id}>
                      {item.display_name} · {item.id}
                    </option>
                  ))}
              </select>
            </label>
            <Pagination list={users} />
          </>
        )}
        <label>
          目录角色
          <select
            className="input"
            value={role}
            onChange={(event) => setRole(event.target.value as Role)}
          >
            {Object.entries(roles).map(([id, label]) => (
              <option key={id} value={id}>
                {label}
              </option>
            ))}
          </select>
        </label>
        {person && (
          <label>
            <input
              type="checkbox"
              checked={enabled}
              onChange={(event) => setEnabled(event.target.checked)}
            />{' '}
            启用成员
          </label>
        )}
        <Button
          variant="primary"
          disabled={!user || (person?.role === role && enabled === (person.status === 'active'))}
          onClick={() => setConfirm(true)}
        >
          核对变更
        </Button>
      </div>
    </Dialog>
  )
}

function Access({ org, person, close }: { org: Organization; person: Member; close: () => void }) {
  const clients = usePagedList(org.identity_app_id, (cursor) =>
    listClients(org.identity_app_id, { cursor, limit: 20 }),
  )
  const [client, setClient] = useState('')
  const [confirm, setConfirm] = useState(false)
  const admission = useAsync(client, () =>
    client ? directory.getAdmission(person, client) : Promise.resolve(null),
  )
  const current = admission.data
  const allowed = current?.status === 'active'
  const target = clients.items.find((item) => item.client_id === client)
  const canGrant =
    person.status === 'active' && org.status === 'active' && target?.status === 'active'
  if (confirm && target)
    return (
      <ReasonDialog
        open
        title={allowed ? '撤销项目准入' : '开放项目准入'}
        danger={allowed}
        description={
          person.user_id +
          ' → ' +
          target.name +
          ' · ' +
          client +
          '。只控制登录，不改变业务权限。撤销不保证下游会话即时退出。'
        }
        confirmLabel="确认变更"
        onClose={() => setConfirm(false)}
        onReconcile={async () => {
          if (await admission.reload()) setConfirm(false)
          return false
        }}
        onSubmit={async (reason) => {
          await directory.saveAdmission(person, client, {
            status: allowed ? 'revoked' : 'active',
            config_version: current?.config_version ?? 0,
            reason,
          })
          void admission.reload()
        }}
      />
    )
  return (
    <Dialog open title="项目准入" onClose={close}>
      <div className="form">
        <p className="mono">{person.user_id}</p>
        <label>
          客户端
          <select
            className="input"
            value={client}
            onChange={(event) => setClient(event.target.value)}
          >
            <option value="">选择项目客户端</option>
            {clients.items
              .filter(
                (item) =>
                  item.app_id === org.identity_app_id &&
                  !item.system &&
                  item.grant_types.includes('authorization_code'),
              )
              .map((item) => (
                <option key={item.client_id} value={item.client_id}>
                  {item.name} · {item.client_id}
                </option>
              ))}
          </select>
        </label>
        <Pagination list={clients} />
        {client &&
          (admission.loading || admission.refreshing ? (
            <Loading />
          ) : admission.error ? (
            <ErrorNotice error={admission.error} onRetry={admission.reload} />
          ) : (
            <>
              <p role="status">
                {allowed ? '准入已配置' : '未开放准入'}
                {!canGrant ? ' · 当前组织、成员或客户端未启用' : ''}
              </p>
              <Button
                disabled={!target || (!allowed && !canGrant)}
                variant={allowed ? 'danger' : 'primary'}
                onClick={() => setConfirm(true)}
              >
                {allowed ? '撤销准入' : '开放准入'}
              </Button>
            </>
          ))}
      </div>
    </Dialog>
  )
}
