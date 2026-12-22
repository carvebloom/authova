import { useState } from 'react'
import { Link } from 'react-router-dom'
import * as directory from '../../api/organizations'
import type { Organization } from '../../api/organizations'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { EmptyState } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { matchesSearch } from '../../shared/utils/search'
import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { Icon } from '../../shared/components/Icon'
import { Pagination } from './Pagination'
import { Create } from './OrganizationCreate'

export function Directory() {
  const list = usePagedList('organizations', directory.listOrganizations)
  const [query, setQuery] = useState('')
  const orgs = list.items.filter((item) =>
    matchesSearch(query, item.name, item.slug, item.id, item.identity_app_id),
  )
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
          hint="默认创建独立身份域，也可选择已有的团队身份域。现有应用的用户不会自动加入。"
        />
      )}
      {list.items.length > 0 && (
        <DirectorySearch
          label="搜索组织"
          hint="名称、标识、组织或身份域 ID"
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
          sources={list.items.filter((org) => org.status === 'active')}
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
