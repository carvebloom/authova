import { useProtection } from '../../app/protectionState'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router-dom'
import * as api from '../../api/endpoints'
import type { AppInput } from '../../api/types'
import { useSession } from '../session/useSession'
import { usePagedList } from '../../shared/hooks/usePagedList'
import { type PendingCreate } from '../../shared/utils/idempotency'
import { Button, IconButton } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, ForbiddenState, Loading } from '../../shared/components/States'
import { StatusBadge } from '../../shared/components/StatusBadge'
import { LoadMore } from '../../shared/components/LoadMore'
import { matchesSearch } from '../../shared/utils/search'
import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { Icon } from '../../shared/components/Icon'
import { PageHeader } from '../../shared/components/PageHeader'
import { formatTime } from '../../shared/utils/format'
import { CreateAppDialog } from './CreateAppDialog'

export function AppsPage() {
  const { canCreateApps } = useSession()
  const navigate = useNavigate()
  const list = usePagedList('apps', (cursor, signal) => api.listApps({ cursor, limit: 20 }, signal))
  const [createOpen, setCreateOpen] = useState(false)
  // 结果未知的创建请求：键与内容保留在内存中，核对/放弃前不允许当作新创建
  const [pending, setPending] = useState<PendingCreate<AppInput> | null>(null)
  const releasePending = useProtection(pending !== null)

  const openCreate = () => setCreateOpen(true)
  const activeCount = list.items.filter((app) => app.status === 'active').length
  const mfaCount = list.items.filter((app) => app.require_mfa).length
  const [query, setQuery] = useState('')
  const apps = list.items.filter((app) => matchesSearch(query, app.name, app.slug, app.app_key))
  const hasMore = list.nextCursor !== null

  return (
    <section className="app-directory" aria-label="应用列表">
      <PageHeader
        title="应用"
        sub="查看和管理当前账号可访问的应用。"
        actions={
          <>
            <IconButton icon="refresh" label="刷新列表" onClick={list.reload} />
            {canCreateApps ? (
              <Button variant="primary" icon="plus" onClick={openCreate}>
                {pending ? '处理未确认的创建' : '创建应用'}
              </Button>
            ) : null}
          </>
        }
      />

      {pending ? (
        <div className="notice notice-warn" role="alert">
          <div className="notice-body">
            <p className="notice-title">
              未确认的创建请求：应用「{pending.payload.name}」（{pending.payload.slug}）
            </p>
            <p className="notice-detail">
              提交于 {formatTime(new Date(pending.at).toISOString())}
              ，结果未知，该应用可能已创建成功。
              窗口期内可打开创建对话框用原幂等键重试（内容须保持一致）；超过 10
              分钟请先在列表中核对实际状态。 核对确认未生效前，不会把同一表单当作新的创建。
            </p>
          </div>
          <div className="dialog-actions">
            <Button size="sm" onClick={list.reload}>
              刷新列表
            </Button>
            <Button size="sm" variant="danger" onClick={() => setPending(null)}>
              已核对，确认未生效
            </Button>
          </div>
        </div>
      ) : null}

      {list.items.length > 0 ? (
        <section className="apps-summary" aria-label="应用统计">
          <dl className="apps-summary-grid">
            <div className="apps-stat">
              <dt>{hasMore ? '已加载应用' : '可访问应用'}</dt>
              <dd>{list.items.length} 个</dd>
            </div>
            <div className="apps-stat">
              <dt>活跃状态</dt>
              <dd>{activeCount} 个</dd>
            </div>
            <div className="apps-stat">
              <dt>要求用户 MFA</dt>
              <dd>{mfaCount} 个</dd>
            </div>
          </dl>
          <p className="apps-summary-note">
            {hasMore
              ? `统计仅覆盖当前已加载的 ${list.items.length} 个应用，不代表可访问应用总量；加载更多后更新。`
              : '已加载全部可访问应用，统计覆盖当前完整列表。'}
          </p>
        </section>
      ) : null}

      {list.loading ? (
        <Loading />
      ) : list.error && list.items.length === 0 ? (
        list.error.isForbidden ? (
          <ForbiddenState error={list.error} />
        ) : (
          <ErrorNotice error={list.error} onRetry={list.reload} />
        )
      ) : list.items.length === 0 ? (
        <EmptyState
          title="暂无应用"
          hint={
            canCreateApps
              ? '创建第一个应用，开始管理用户、客户端与连接。'
              : '当前账号下还没有可查看的应用。'
          }
          action={
            canCreateApps ? (
              <Button variant="primary" onClick={openCreate}>
                创建应用
              </Button>
            ) : null
          }
        />
      ) : (
        <>
          {list.error ? <ErrorNotice error={list.error} onRetry={list.reload} /> : null}
          <DirectorySearch
            label="搜索应用"
            hint="应用名称、Slug 或 App Key"
            value={query}
            change={setQuery}
            shown={apps.length}
            total={list.items.length}
            more={hasMore}
          />
          {!apps.length ? (
            <EmptyState
              title="没有匹配的应用"
              hint={hasMore ? '可加载更多应用后再试。' : '换个关键词或清除筛选。'}
            />
          ) : (
            <div className="table-scroll">
              <table className="table">
                <thead>
                  <tr>
                    <th scope="col">名称</th>
                    <th scope="col">Slug</th>
                    <th scope="col">状态</th>
                    <th scope="col">创建时间</th>
                    <th scope="col">
                      <span className="visually-hidden">操作</span>
                    </th>
                  </tr>
                </thead>
                <tbody>
                  {apps.map((app) => (
                    <tr key={app.id}>
                      <td data-label="名称">
                        <Link className="table-link" to={`/apps/${app.id}`}>
                          <span className="tile">
                            <Icon name="apps" size={17} />
                          </span>
                          <bdi>{app.name}</bdi>
                        </Link>
                      </td>
                      <td data-label="Slug" className="mono">
                        {app.slug}
                      </td>
                      <td data-label="状态">
                        <StatusBadge status={app.status} />
                      </td>
                      <td data-label="创建时间" className="nowrap">
                        {formatTime(app.created_at)}
                      </td>
                      <td data-label="操作" className="table-actions">
                        <Link className="btn btn-ghost btn-sm" to={`/apps/${app.id}`}>
                          管理 <Icon name="chevron-right" size={14} />
                        </Link>
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
          {list.loadMoreError ? <ErrorNotice error={list.loadMoreError} /> : null}
          <LoadMore
            nextCursor={list.nextCursor}
            loading={list.loadingMore}
            onLoadMore={list.loadMore}
          />
        </>
      )}

      <CreateAppDialog
        key={createOpen ? 'open' : 'closed'}
        open={createOpen}
        pending={pending}
        onClose={() => setCreateOpen(false)}
        onUnknown={(next) => setPending(next)}
        onCreated={(app) => {
          releasePending()
          setPending(null)
          setCreateOpen(false)
          list.reload()
          navigate(`/apps/${app.id}`)
        }}
      />
    </section>
  )
}
