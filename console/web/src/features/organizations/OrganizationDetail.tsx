import { useState } from 'react'
import { Link } from 'react-router-dom'
import * as directory from '../../api/organizations'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { ReasonDialog } from '../../shared/components/ReasonDialog'
import { CopyButton } from '../../shared/components/CopyButton'
import { Icon } from '../../shared/components/Icon'
import { Members } from './Members'

export function Detail({ id }: { id: string }) {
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
