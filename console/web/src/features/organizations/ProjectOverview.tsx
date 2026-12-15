import { useState } from 'react'
import type { Client } from '../../api/types'
import { listClients } from '../../api/endpoints'
import { getAdmission, type Member, type Organization } from '../../api/organizations'
import { useAsync } from '../../shared/hooks/useAsync'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { LoadMore } from '../../shared/components/LoadMore'
import { Loading } from '../../shared/components/States'

import { projectClients } from './projectClients'

export function ProjectOverview({
  org,
  members,
  more,
  load,
  loading,
  revision,
  review,
}: {
  org: Organization
  members: Member[]
  more: boolean
  load: () => void
  revision: number
  loading: boolean
  review: (member: Member, client: Client) => void
}) {
  const clients = usePagedList(org.identity_app_id, (cursor) =>
    listClients(org.identity_app_id, { cursor, limit: 20 }),
  )
  const [selected, setSelected] = useState('')
  const available = projectClients(clients.items, org)
  const client = available.find((c) => c.client_id === selected)
  return (
    <div className="project-overview">
      <label>
        按项目核对登录权限
        <select
          className="input"
          value={selected}
          onChange={(event) => setSelected(event.target.value)}
        >
          <option value="">选择项目客户端</option>
          {available.map((c) => (
            <option key={c.client_id} value={c.client_id}>
              {selected === c.client_id ? c.name : c.name + ' · ' + c.client_id}
            </option>
          ))}
        </select>
      </label>
      {clients.loading && <Loading />}
      {clients.error && <ErrorNotice error={clients.error} onRetry={clients.reload} />}
      {clients.loadMoreError && <ErrorNotice error={clients.loadMoreError} />}
      <LoadMore
        nextCursor={clients.nextCursor}
        loading={clients.loadingMore}
        onLoadMore={clients.loadMore}
      />
      {!clients.loading && !clients.error && !clients.nextCursor && !available.length && (
        <p>暂无授权码客户端，请先在身份域内创建。</p>
      )}
      {client && (
        <Rows
          key={client.client_id}
          org={org}
          client={client}
          members={members}
          more={more}
          loading={loading}
          load={load}
          revision={revision}
          review={review}
        />
      )}
    </div>
  )
}

type RowsProps = Parameters<typeof ProjectOverview>[0] & { client: Client }

// Bound fan-out independently of how many member pages have been loaded.
// Never infer a denial from a missing or failed read.
function Rows({ org, client, members, more, loading, load, revision, review }: RowsProps) {
  const [offset, setOffset] = useState(0)
  const size = 5
  const start = offset >= members.length ? 0 : offset
  const page = members.slice(start, start + size)
  const key = JSON.stringify([
    revision,
    client.client_id,
    ...page.map((m) => [m.id, m.user_id, m.config_version]),
  ])
  const state = useAsync(key, () =>
    Promise.all(
      page.map(async (person) => {
        try {
          return await getAdmission(person, client.client_id)
        } catch {
          return undefined
        }
      }),
    ),
  )
  if (!page.length) return <p>当前没有可核对的成员。</p>
  const grants = state.data
  const unknown = grants?.filter((g) => g === undefined).length
  const enabled = (person: Member) =>
    org.status === 'active' && client.status === 'active' && person.status === 'active'
  return (
    <>
      <code>{client.client_id}</code>
      <div className="guide-line">
        <span>
          第 {start + 1}–{start + page.length} 位 · 已加载 {members.length} 位
          {more ? '，还有更多' : ''}
        </span>
        <Button size="sm" loading={state.refreshing} onClick={() => void state.reload()}>
          刷新准入
        </Button>
      </div>
      <p className="form-help">
        仅显示本页准入配置。账号、组织和客户端均须有效，业务角色由项目管理。
      </p>
      {state.loading || state.refreshing ? (
        <Loading />
      ) : state.error ? (
        <ErrorNotice error={state.error} onRetry={state.reload} />
      ) : (
        <>
          <p role="status">
            本页已开放{' '}
            {page.filter((m, i) => enabled(m) && grants?.[i]?.status === 'active').length} · 未核实{' '}
            {unknown}
          </p>
          {page.map((person, i) => {
            const grant = grants?.[i]
            const blocked = !enabled(person)
            const label =
              grant === undefined
                ? '未核实'
                : grant === null
                  ? '未配置'
                  : grant.status === 'active'
                    ? '已开放'
                    : '已撤销'
            return (
              <div className="project-row" key={person.id}>
                <div>
                  <bdi>{person.display_name || '未设置昵称'}</bdi>
                  <code>{person.user_id}</code>
                </div>
                <span
                  className={
                    'badge badge-' +
                    (blocked || grant === undefined
                      ? 'warn'
                      : grant?.status === 'active'
                        ? 'ok'
                        : 'muted')
                  }
                >
                  {label}
                  {blocked ? ' · 已停用' : ''}
                </span>
                <Button size="sm" onClick={() => review(person, client)}>
                  查看准入
                </Button>
              </div>
            )
          })}
        </>
      )}
      {(start > 0 || start + size < members.length || more) && (
        <div className="page-actions">
          <Button disabled={!start} onClick={() => setOffset(start - size)}>
            上一页
          </Button>
          {start + size < members.length ? (
            <Button onClick={() => setOffset(start + size)}>下一页</Button>
          ) : (
            more && (
              <Button loading={loading} onClick={load}>
                加载更多成员
              </Button>
            )
          )}
        </div>
      )}
    </>
  )
}
