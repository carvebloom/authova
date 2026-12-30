import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useOrganizationSearch } from './useOrganizationSearch'
import type { Organization } from '../../api/organizations'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { EmptyState } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { Icon } from '../../shared/components/Icon'
import { Pagination } from './Pagination'
import { Create } from './OrganizationCreate'

export function Directory() {
  const { list, query, setQuery, pending } = useOrganizationSearch()
  const orgs = list.items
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
      {!pending && !query.trim() && !list.loading && !list.error && !list.items.length && (
        <EmptyState
          title="还没有组织"
          hint="默认创建独立身份域，也可选择已有的团队身份域。现有应用的用户不会自动加入。"
        />
      )}
      <DirectorySearch
        label="搜索组织"
        hint="名称或标识前缀、完整组织或身份域 ID"
        value={query}
        change={setQuery}
        shown={orgs.length}
        total={list.items.length}
        more={!!list.nextCursor}
        remote
        loading={pending || list.loading}
      />
      {query.trim() && !pending && !list.loading && !list.error && !orgs.length && (
        <p>没有匹配的组织。试试名称开头、组织标识或完整 ID。</p>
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
