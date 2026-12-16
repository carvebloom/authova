import { useState } from 'react'
import { Link } from 'react-router-dom'
import { ProjectOverview } from './ProjectOverview'
import type { Client } from '../../api/types'
import * as directory from '../../api/organizations'
import type { Organization, Member, Role } from '../../api/organizations'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { EmptyState } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { CopyButton } from '../../shared/components/CopyButton'
import { matchesSearch } from '../../shared/utils/search'
import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { Icon } from '../../shared/components/Icon'
import { roles } from './organizationRoles'
import { Pagination } from './Pagination'
import { MemberEditor } from './MemberEditor'
import { Access } from './MemberAccess'

export function Members({ org }: { org: Organization }) {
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
