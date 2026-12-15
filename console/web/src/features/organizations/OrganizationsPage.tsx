import { useState, useRef, type FormEvent } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useSession } from '../session/useSession'
import { useProtection } from '../../app/protectionState'
import { ApiError } from '../../api/client'
import { lookupUsers, validUserQuery } from '../users/userLookup'
import { ProjectOverview } from './ProjectOverview'
import { projectClients } from './projectClients'
import type { Client } from '../../api/types'
import { listClients } from '../../api/endpoints'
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
import { CopyButton } from '../../shared/components/CopyButton'
import { matchesSearch } from '../../shared/utils/search'
import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { Icon } from '../../shared/components/Icon'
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
  const [query, setQuery] = useState('')
  const orgs = list.items.filter((item) => matchesSearch(query, item.name, item.slug))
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
      {list.items.length > 0 && (
        <DirectorySearch
          label="搜索组织"
          hint="组织名称或标识"
          value={query}
          change={setQuery}
          shown={orgs.length}
          total={list.items.length}
          more={!!list.nextCursor}
        />
      )}
      {!orgs.length && list.items.length > 0 && (
        <p>没有匹配的组织。请更改筛选条件{list.nextCursor ? '或加载更多' : ''}。</p>
      )}
      {orgs.map((org) => (
        <Link className="panel org-row" key={org.id} to={'/organizations/' + org.id}>
          <span className="tile">
            <Icon name="users" />
          </span>
          <span className="org-label">
            <strong>{org.name}</strong>
            <small>{org.slug}</small>
          </span>
          <StatusBadge status={org.status} />
          <Icon name="chevron-right" size={16} />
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
        sub={
          <>
            <StatusBadge status={org.status} /> <span className="org-slug">{org.slug}</span>
          </>
        }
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
      {org.status === 'pending_bootstrap' && (
        <div className="notice notice-info">
          先在身份域中注册普通用户，添加首位组织所有者，再启用组织并开放项目准入。
        </div>
      )}
      <div className="org-workspace">
        <Members org={org} />
        <aside className="panel realm">
          <h2 className="panel-title">
            <Icon name="lock" size={17} />
            身份域
          </h2>
          <div className="realm-id">
            <span>签发地址 · Issuer</span>
            {app.issuer && <CopyButton value={app.issuer} label="复制签发地址" />}
          </div>
          <p className="mono">{app.issuer || '暂未返回签发地址'}</p>
          <nav aria-label="身份域管理">
            <Link to={'/apps/' + app.id + '/users'}>
              <Icon name="users" />
              身份域用户
              <Icon name="chevron-right" />
            </Link>
            <Link to={'/apps/' + app.id + '/clients'}>
              <Icon name="clients" />
              客户端
              <Icon name="chevron-right" />
            </Link>
            <Link to={'/apps/' + app.id + '/audit'}>
              <Icon name="audit" />
              审计日志
              <Icon name="chevron-right" />
            </Link>
          </nav>
          <p>
            组织角色不授予业务系统权限。已获准的组织所有者或管理员可从项目登录后，在账号安全页邀请普通成员。
          </p>
          {active && app.issuer && (
            <CopyButton value={app.issuer + '/ui/account/team'} label="复制团队管理入口" />
          )}
        </aside>
      </div>
      <ReasonDialog
        open={confirm}
        title={(active ? '停用' : '启用') + '「' + org.name + '」'}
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
  const [query, setQuery] = useState('')
  const people = list.items.filter((person) =>
    matchesSearch(query, person.display_name, person.user_id, roles[person.role as Role]),
  )
  const [selected, setSelected] = useState<Member | null>(null)
  const [adding, setAdding] = useState(false)
  const [access, setAccess] = useState<Member | null>(null)
  const [overview, setOverview] = useState(false)
  const [project, setProject] = useState<Client | null>(null)
  const [revision, setRevision] = useState(0)
  const close = () => {
    setSelected(null)
    setAdding(false)
  }
  return (
    <section className="panel roster">
      <PageHeader
        level={2}
        title="成员与准入"
        actions={
          <>
            <Button aria-pressed={overview} onClick={() => setOverview(!overview)}>
              {overview ? '返回成员' : '项目总览'}
            </Button>
            <Button icon="plus" variant="primary" onClick={() => setAdding(true)}>
              添加成员
            </Button>
          </>
        }
      />
      {overview ? (
        <>
          <ProjectOverview
            org={org}
            members={list.items}
            more={!!list.nextCursor}
            loading={list.loadingMore}
            load={list.loadMore}
            revision={revision}
            review={(person, client) => {
              setProject(client)
              setAccess(person)
            }}
          />
          {list.error && <ErrorNotice error={list.error} onRetry={list.reload} />}
          {list.loadMoreError && <ErrorNotice error={list.loadMoreError} />}
        </>
      ) : (
        <>
          {!!list.items.length && (
            <DirectorySearch
              label="搜索成员"
              hint="昵称、用户 ID 或角色"
              value={query}
              change={setQuery}
              shown={people.length}
              total={list.items.length}
              more={!!list.nextCursor}
            />
          )}
          {!people.length && !list.loading && !list.error && (
            <EmptyState
              title={list.items.length ? '没有匹配的成员' : '暂无成员'}
              hint={
                list.items.length
                  ? list.nextCursor
                    ? '可加载更多成员后再试。'
                    : '换个关键词或清除筛选。'
                  : '先添加成员，再为成员开放指定项目。'
              }
            />
          )}
          {people.map((person) => (
            <div key={person.id} className="member-row">
              <span className="tile" aria-hidden="true">
                {Array.from(person.display_name?.trim() || '')[0] || <Icon name="users" />}
              </span>
              <div className="member-info">
                <Link to={'/apps/' + org.identity_app_id + '/users/' + person.user_id}>
                  <bdi>{person.display_name?.trim() || '未设置昵称'}</bdi>
                </Link>
                <span>
                  {roles[person.role as Role]} <StatusBadge status={person.status} />
                </span>
                <div className="member-id">
                  <span className="mono">{person.user_id}</span>
                  <CopyButton value={person.user_id} label="复制用户 ID" />
                </div>
              </div>
              <div className="page-actions">
                <Button variant="ghost" onClick={() => setSelected(person)}>
                  管理成员
                </Button>
                <Button onClick={() => setAccess(person)}>项目准入</Button>
              </div>
            </div>
          ))}
          <Pagination list={list} />
        </>
      )}
      {(adding || selected) && (
        <MemberEditor
          members={list.items}
          org={org}
          person={selected}
          close={close}
          refresh={list.reload}
        />
      )}
      {access && (
        <Access
          org={org}
          person={access}
          project={project}
          close={() => {
            setAccess(null)
            setProject(null)
            setRevision((n) => n + 1)
          }}
        />
      )}
    </section>
  )
}

function MemberEditor({
  members,
  org,
  person,
  close,
  refresh,
}: {
  members: Member[]
  org: Organization
  person: Member | null
  close: () => void
  refresh: () => Promise<boolean>
}) {
  const [input, setInput] = useState('')
  const [query, setQuery] = useState('')
  const [invalid, setInvalid] = useState(false)
  const users = usePagedList(
    JSON.stringify([org.identity_app_id, query]),
    (cursor) => lookupUsers(org.identity_app_id, query, cursor),
    !person,
  )
  const [role, setRole] = useState<Role>((person?.role as Role) ?? 'member')
  const [user, setUser] = useState(person?.user_id ?? '')
  const searching = input.trim() !== query
  const eligible = users.items.filter(
    (item) =>
      item.id &&
      item.app_id === org.identity_app_id &&
      item.status === 'active' &&
      !item.admin_role,
  )
  const chosen = eligible.find((item) => item.id === user)
  const existing = !person && members.some((member) => member.user_id === user)
  // A previous choice of owner/admin must never carry over to a new account.
  function selectUser(id: string) {
    setUser(id)
    setRole('member')
  }
  function search(event: FormEvent) {
    event.preventDefault()
    selectUser('')
    const q = input.trim()
    const valid = validUserQuery(q)
    setInvalid(!valid)
    if (!valid) return
    if (q === query) void users.reload()
    else setQuery(q)
  }
  const [enabled, setEnabled] = useState(person?.status !== 'disabled')
  const [confirm, setConfirm] = useState(false)
  const display = (person?.display_name ?? chosen?.display_name)?.trim()
  if (confirm)
    return (
      <ReasonDialog
        open
        title={enabled ? '确认成员权限' : '停用成员'}
        danger={!enabled || role === 'owner'}
        summary={
          <dl className="review-facts">
            <dt>组织</dt>
            <dd>
              <bdi>{org.name}</bdi>
            </dd>
            <dt>成员</dt>
            <dd>
              <bdi>{display || '未设置昵称'}</bdi>
              <code>{user}</code>
            </dd>
            <dt>目录角色</dt>
            <dd>{roles[role]}</dd>
          </dl>
        }
        description={
          !enabled
            ? '停用后不能再通过组织登录，已有业务会话可能持续至到期。'
            : person?.status === 'disabled'
              ? '重新启用会恢复尚未撤销的项目准入。'
              : '目录角色不会自动授予项目权限。'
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
          <div className="selected-user">
            <strong>
              <bdi>{display}</bdi>
            </strong>
            <p className="mono">{user}</p>
          </div>
        ) : (
          <>
            <form className="search-bar" role="search" onSubmit={search}>
              <input
                type="search"
                aria-label="查找身份域用户"
                className="input"
                placeholder="用户 ID、完整邮箱或手机号"
                value={input}
                aria-invalid={invalid}
                onChange={(e) => {
                  setInput(e.target.value)
                  selectUser('')
                  setInvalid(false)
                }}
              />
              <Button type="submit">查找</Button>
              {(query || input) && (
                <Button
                  type="button"
                  onClick={() => {
                    setInput('')
                    setQuery('')
                    selectUser('')
                    setInvalid(false)
                  }}
                >
                  清除
                </Button>
              )}
            </form>
            {invalid && <p role="alert">请输入完整邮箱、用户 ID 或带国家码的手机号。</p>}
            {!searching && (
              <>
                <label>
                  选择身份域内的普通用户
                  <select
                    className="input"
                    value={user}
                    disabled={users.loading || !!users.error || !eligible.length}
                    onChange={(event) => selectUser(event.target.value)}
                  >
                    <option value="">请选择</option>
                    {eligible.map((item) => (
                      <option key={item.id} value={item.id}>
                        {item.display_name || '未设置昵称'} · {item.id}
                      </option>
                    ))}
                  </select>
                </label>
                {existing && <p role="status">该账号已在成员列表中，请返回列表管理权限。</p>}
                {chosen && (
                  <div className="selected-user">
                    <bdi>{chosen.display_name || '未设置昵称'}</bdi>
                    <p className="mono">{chosen.id}</p>
                  </div>
                )}
                {!users.loading && !users.error && !eligible.length && (
                  <p role="status">
                    {users.nextCursor
                      ? '本页没有可选的普通用户，请加载更多。'
                      : '没有匹配的在用普通账号。请先让对方在此身份域完成注册。'}
                  </p>
                )}
                <Pagination list={users} />
              </>
            )}
          </>
        )}
        <label>
          目录角色
          <select
            className="input"
            value={role}
            disabled={!person && (!chosen || existing)}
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
          disabled={
            !user ||
            (!person && (searching || !chosen || existing || !!users.error)) ||
            (person?.role === role && enabled === (person.status === 'active'))
          }
          onClick={() => setConfirm(true)}
        >
          核对变更
        </Button>
      </div>
    </Dialog>
  )
}

function Access({
  org,
  person,
  close,
  project,
}: {
  org: Organization
  person: Member
  close: () => void
  project: Client | null
}) {
  const clients = usePagedList(
    org.identity_app_id,
    (cursor) => listClients(org.identity_app_id, { cursor, limit: 20 }),
    !project,
  )
  const [client, setClient] = useState(project?.client_id ?? '')
  const [confirm, setConfirm] = useState(false)
  const admission = useAsync(client, () =>
    client ? directory.getAdmission(person, client) : Promise.resolve(null),
  )
  const current = admission.data
  const allowed = current?.status === 'active'
  const eligible = projectClients(project ? [project] : clients.items, org)
  const target = eligible.find((item) => item.client_id === client)
  const canGrant =
    person.status === 'active' && org.status === 'active' && target?.status === 'active'
  if (confirm && target)
    return (
      <ReasonDialog
        open
        title={allowed ? '撤销项目准入' : '开放项目准入'}
        danger={allowed}
        summary={
          <dl className="review-facts">
            <dt>成员</dt>
            <dd>
              <bdi>{person.display_name || '未设置昵称'}</bdi>
              <code>{person.user_id}</code>
            </dd>
            <dt>客户端</dt>
            <dd>
              <bdi>{target.name}</bdi>
              <code>{client}</code>
            </dd>
            <dt>登录准入</dt>
            <dd>{allowed ? '已开放 → 撤销' : '未开放 → 开放'}</dd>
          </dl>
        }
        description={
          allowed
            ? '撤销后将拒绝新的登录。已有业务会话可能持续至到期。'
            : '仅允许该成员登录此客户端，不授予业务操作权限。'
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
        <div className="selected-user">
          <strong>
            <bdi>{person.display_name || '未设置昵称'}</bdi>
          </strong>{' '}
          · {roles[person.role as Role]}
          <p className="mono">{person.user_id}</p>
        </div>
        <label>
          客户端
          <select
            className="input"
            value={client}
            disabled={!!project}
            onChange={(event) => setClient(event.target.value)}
          >
            <option value="">选择项目客户端</option>
            {eligible.map((item) => (
              <option key={item.client_id} value={item.client_id}>
                {item.name} · {item.client_id}
              </option>
            ))}
          </select>
        </label>
        {target && (
          <div className="client-fingerprint">
            <bdi>{target.name}</bdi>
            <code>{target.client_id}</code>
          </div>
        )}
        {!project && <Pagination list={clients} />}
        {!clients.loading && !clients.error && !eligible.length && !clients.nextCursor && (
          <p>
            没有可选的授权码客户端。
            <Link to={'/apps/' + org.identity_app_id + '/clients'}>管理客户端</Link>
          </p>
        )}
        {!client && eligible.length > 0 && (
          <p className="form-help">选择客户端后可查看或变更该成员的登录权限。</p>
        )}
        {client &&
          (admission.loading || admission.refreshing ? (
            <Loading />
          ) : admission.error ? (
            <ErrorNotice error={admission.error} onRetry={admission.reload} />
          ) : (
            <>
              <p
                className={allowed && canGrant ? 'notice notice-ok' : 'notice notice-warn'}
                role="status"
              >
                {allowed ? '准入已配置' : '未开放准入'}
                {org.status !== 'active'
                  ? ' · 组织未启用'
                  : person.status !== 'active'
                    ? ' · 成员已停用'
                    : target?.status !== 'active'
                      ? ' · 客户端不可用'
                      : ''}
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
