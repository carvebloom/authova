import { useState } from 'react'
import { Link } from 'react-router-dom'
import { projectClients } from './projectClients'
import type { Client } from '../../api/types'
import { listClients } from '../../api/endpoints'
import * as directory from '../../api/organizations'
import type { Organization, Member, Role } from '../../api/organizations'
import { useAsync } from '../../shared/hooks/useAsync'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { Button } from '../../shared/components/Button'
import { Loading } from '../../shared/components/States'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { Dialog } from '../../shared/components/Dialog'
import { roles } from './organizationRoles'
import { Pagination } from './Pagination'

export function Access({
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
            <dt>组织</dt>
            <dd>
              {org.name} · {org.slug}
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
            : target.organization_id || current
              ? '仅允许该成员登录此客户端，不授予业务操作权限。'
              : '首次开放将把此客户端永久绑定到当前组织。撤销全部准入后也不能转给其他组织。'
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
