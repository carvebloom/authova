import { useOperationAccess } from '../operations/useOperationAccess'
import { UserHistory } from '../operations/UserTools'
import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import * as api from '../../api/endpoints'
import { useAsync } from '../../shared/hooks/useAsync'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, ForbiddenState, Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { LoadMore } from '../../shared/components/LoadMore'
import { adminRoleLabel, formatTime, joinList, shortenId } from '../../shared/utils/format'
import { AdminRoleDialog } from './AdminRoleDialog'

export function UserDetailPage() {
  const { appId = '', userId = '' } = useParams<{ appId: string; userId: string }>()
  return <UserDetail key={appId + ':' + userId} appId={appId} userId={userId} />
}
function UserDetail({ appId, userId }: { appId: string; userId: string }) {
  const { canMutate, canManageAdministrators } = useAppCapabilities()
  const access = useOperationAccess(appId, canMutate)
  const user = useAsync(`user:${appId}:${userId}`, () => api.getUser(appId, userId))
  const sessions = usePagedList(`sessions:${appId}:${userId}`, (cursor) =>
    api.listUserSessions(appId, userId, { cursor, limit: 20 }),
  )
  const [disableOpen, setDisableOpen] = useState(false)
  const [enableOpen, setEnableOpen] = useState(false)
  const [revoking, setRevoking] = useState<{ id: string } | null>(null)
  const [roleOpen, setRoleOpen] = useState(false)
  const [generation, renew] = useState(0)
  const [history, showHistory] = useState(false)
  const [notice, setNotice] = useState<string | null>(null)
  const refreshIdentity = async () => {
    const [profile, activity] = await Promise.all([user.reload(), sessions.reload()])
    return profile && activity
  }

  if (user.loading) return <Loading />
  if (user.error || !user.data) {
    if (user.error?.isForbidden) return <ForbiddenState error={user.error} />
    return <ErrorNotice error={user.error} onRetry={user.reload} />
  }
  const u = user.data
  const disabled = u.status === 'disabled'
  const quarantined = u.status === 'quarantined'

  return (
    <div className="tab-panel">
      <p className="back-row">
        <Link to={`/apps/${appId}/users`} className="table-link">
          ← 返回用户列表
        </Link>
      </p>

      <div className="page-head">
        <div>
          <h2 className="section-title">{u.display_name || '未命名用户'}</h2>
          <p className="page-sub mono">{u.id}</p>
        </div>
        <div className="page-actions">
          <Button aria-expanded={history} onClick={() => showHistory(!history)}>
            {history ? '收起安全记录' : '安全与历史'}
          </Button>
          {canManageAdministrators && u.status === 'active' && !user.refreshing ? (
            <Button
              onClick={() => {
                setNotice(null)
                setRoleOpen(true)
              }}
            >
              {u.admin_role ? '变更管理员角色' : '设为管理员'}
            </Button>
          ) : null}
          {access.data?.direct && disabled && !user.refreshing ? (
            <Button
              variant="primary"
              onClick={() => {
                setNotice(null)
                setEnableOpen(true)
              }}
            >
              恢复用户
            </Button>
          ) : null}
          {access.data?.direct && u.status === 'active' && !user.refreshing ? (
            <Button
              variant="danger"
              onClick={() => {
                setNotice(null)
                setDisableOpen(true)
              }}
            >
              禁用用户
            </Button>
          ) : null}
        </div>
      </div>

      {canMutate && access.error && <ErrorNotice error={access.error} onRetry={access.reload} />}
      {canMutate && access.data && !access.data.direct && !quarantined && (
        <div className="notice" role="status">
          {access.data.actions.length === 0
            ? '当前仅可读取账号。'
            : access.data.review
              ? '已开启双人复核。请在「安全与历史」提交申请，由另一位所有者在「复核与报表」审批。'
              : '当前管理员权限受限，请在「安全与历史」查看可用操作。'}
        </div>
      )}
      {quarantined ? (
        <div className="notice notice-warn" role="status">
          该身份处于恢复隔离，请由部署管理员核验并执行本地恢复流程。
        </div>
      ) : null}

      {notice ? (
        <div className="notice notice-ok" role="status">
          <div className="notice-body">
            <p className="notice-title">{notice}</p>
          </div>
        </div>
      ) : null}

      {history && (
        <UserHistory
          access={access}
          key={u.session_epoch}
          generation={generation}
          revoke={
            access.data?.actions.includes('signout') && u.status === 'active'
              ? (id) => setRevoking({ id })
              : undefined
          }
          id={u.id}
          changed={refreshIdentity}
        />
      )}
      <div className="panel">
        <dl className="detail-grid">
          <div className="detail-item">
            <dt>显示名</dt>
            <dd>{u.display_name || '—'}</dd>
          </div>
          <div className="detail-item">
            <dt>状态</dt>
            <dd>
              <StatusBadge status={u.status} />
            </dd>
          </div>
          <div className="detail-item">
            <dt>邮箱（已脱敏）</dt>
            <dd>{u.email || '—'}</dd>
          </div>
          <div className="detail-item">
            <dt>手机号（已脱敏）</dt>
            <dd>{u.phone || '—'}</dd>
          </div>
          <div className="detail-item">
            <dt>管理员角色</dt>
            <dd>{adminRoleLabel(u.admin_role)}</dd>
          </div>
          <div className="detail-item">
            <dt>会话纪元（session_epoch）</dt>
            <dd>{u.session_epoch}</dd>
          </div>
          <div className="detail-item">
            <dt>创建时间</dt>
            <dd>{formatTime(u.created_at)}</dd>
          </div>
        </dl>
      </div>

      <div className="section-gap page-head">
        <h3 className="section-title">会话</h3>
      </div>
      {sessions.loading ? (
        <Loading />
      ) : sessions.error ? (
        <ErrorNotice error={sessions.error} onRetry={sessions.reload} />
      ) : sessions.items.length === 0 ? (
        <EmptyState title="暂无会话" />
      ) : (
        <>
          <div className="table-scroll">
            <table className="table">
              <thead>
                <tr>
                  <th scope="col">会话 ID</th>
                  <th scope="col">认证方式（amr）</th>
                  <th scope="col">状态</th>
                  <th scope="col">创建时间</th>
                  <th scope="col">过期时间</th>
                  {canMutate ? (
                    <th scope="col">
                      <span className="visually-hidden">操作</span>
                    </th>
                  ) : null}
                </tr>
              </thead>
              <tbody>
                {sessions.items.map((s) => (
                  <tr key={s.id}>
                    <td data-label="会话 ID" className="mono" title={s.id}>
                      {shortenId(s.id)}
                    </td>
                    <td data-label="认证方式（amr）" className="mono">
                      {joinList(s.amr)}
                    </td>
                    <td data-label="状态">
                      <StatusBadge status={s.status} />
                    </td>
                    <td data-label="创建时间" className="nowrap">
                      {formatTime(s.created_at)}
                    </td>
                    <td data-label="过期时间" className="nowrap">
                      {formatTime(s.expires_at)}
                    </td>
                    {canMutate ? (
                      <td data-label="操作" className="table-actions">
                        {s.status === 'active' && u.status === 'active' && !user.refreshing ? (
                          <Button
                            size="sm"
                            variant="danger"
                            onClick={() => {
                              setNotice(null)
                              setRevoking(s)
                            }}
                          >
                            撤销
                          </Button>
                        ) : null}
                      </td>
                    ) : null}
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {sessions.loadMoreError ? <ErrorNotice error={sessions.loadMoreError} /> : null}
          <LoadMore
            nextCursor={sessions.nextCursor}
            loading={sessions.loadingMore}
            onLoadMore={sessions.loadMore}
          />
        </>
      )}

      <ReasonDialog
        open={disableOpen}
        title="禁用用户"
        description="禁用后该用户无法登录，现有会话和刷新令牌将失效；离线访问令牌在过期前仍可能被业务服务接受。"
        confirmLabel="确认禁用"
        danger
        onClose={() => setDisableOpen(false)}
        onReconcile={refreshIdentity}
        onSubmit={async (reason) => {
          await api.disableUser(appId, userId, reason)
          setNotice('用户已禁用。')
          await refreshIdentity()
        }}
      />

      <ReasonDialog
        open={enableOpen}
        title="恢复用户"
        description={`恢复后该用户可重新登录；禁用期间被撤销的会话不会恢复，用户需重新登录。提交将携带当前会话纪元（session_epoch ${u.session_epoch}）做并发校验，期间若用户状态被其他操作修改，服务端会拒绝并需重新核对。`}
        confirmLabel="确认恢复"
        onClose={() => setEnableOpen(false)}
        onReconcile={refreshIdentity}
        onSubmit={async (reason) => {
          await api.enableUser(appId, userId, { reason, session_epoch: u.session_epoch })
          setNotice('用户已恢复；其旧会话保持撤销，需重新登录。')
          await refreshIdentity()
        }}
      />

      <ReasonDialog
        key={revoking?.id}
        open={revoking !== null}
        title="撤销会话"
        description={revoking ? `会话 ${revoking.id} 将立即失效。` : undefined}
        confirmLabel="确认撤销"
        danger
        onClose={() => setRevoking(null)}
        onReconcile={() => {
          renew((n) => n + 1)
          return sessions.reload()
        }}
        onSubmit={async (reason) => {
          if (!revoking) return
          await api.revokeUserSession(appId, userId, revoking.id, reason)
          setNotice('会话已撤销。')
          renew((n) => n + 1)
          sessions.reload()
        }}
      />

      <AdminRoleDialog
        key={`role-${String(roleOpen)}-${u.admin_role ?? ''}`}
        open={roleOpen}
        appId={appId}
        userId={userId}
        currentRole={u.admin_role ?? ''}
        displayName={u.display_name || u.id}
        onClose={() => setRoleOpen(false)}
        onDone={(role) => {
          setNotice(role ? `管理员角色已设置为「${adminRoleLabel(role)}」。` : '管理员角色已撤销。')
          user.reload()
        }}
      />
    </div>
  )
}
