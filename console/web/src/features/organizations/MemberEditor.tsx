import { useState, type FormEvent } from 'react'
import { lookupUsers, validUserQuery } from '../users/userLookup'
import * as directory from '../../api/organizations'
import type { Organization, Member, Role } from '../../api/organizations'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { Dialog } from '../../shared/components/Dialog'
import { roles } from './organizationRoles'
import { Pagination } from './Pagination'

export function MemberEditor({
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
