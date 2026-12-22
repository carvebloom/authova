import { useCursorHistory } from '../../shared/hooks/useCursorHistory'
import { userProjects } from '../../api/accountQueries'
import { useAsync } from '../../shared/hooks/useAsync'
import { Button } from '../../shared/components/Button'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { roleLabel } from '../../shared/utils/format'

export function UserProjects({ app, user }: { app: string; user: string }) {
  const navigation = useCursorHistory(JSON.stringify([app, user]))
  const { cursor, page } = navigation
  const result = useAsync(JSON.stringify([app, user, cursor]), (signal) =>
    userProjects(app, user, cursor, signal),
  )
  if (result.error) return <ErrorNotice error={result.error} onRetry={result.reload} />
  if (!result.data) return <Loading />
  const { memberships, items, next } = result.data
  if (!memberships.length) return <p>未加入组织</p>
  const byOrganization = new Map<string, typeof items>()
  for (const item of items) {
    const group = byOrganization.get(item.organization)
    if (group) group.push(item)
    else byOrganization.set(item.organization, [item])
  }
  return (
    <>
      <p className="form-help">
        以下为组织成员关系和项目授权记录，实际登录还受账号与应用状态限制。
      </p>
      {memberships.map((m) => (
        <section key={m.organization} className="member-group">
          <h4>{m.name}</h4>
          <p>
            {m.role === 'member' ? '成员' : roleLabel(m.role)} ·{' '}
            {m.status === 'active' ? '成员已启用' : '成员已停用'}
            {m.organization_status !== 'active' && ' · 组织已停用'}
          </p>
          {byOrganization.get(m.organization)?.map((p) => (
            <div className="ops-line" key={p.id}>
              <span>
                {p.name} · {p.id}
              </span>
              <span>
                {p.status === 'active' ? '已授权' : '已撤销'}
                {p.client_status !== 'active' && ' · 客户端已停用'}
              </span>
            </div>
          ))}
        </section>
      ))}
      {!items.length && <p>本页暂无项目授权记录</p>}
      {(next || page > 1) && (
        <nav className="ops-controls" aria-label="项目授权分页">
          <Button disabled={page === 1} onClick={navigation.previous}>
            上一页
          </Button>
          <span role="status">
            第 {page} 页 · {items.length} 条授权记录
          </span>
          <Button disabled={!navigation.canAdvance(next)} onClick={() => navigation.advance(next)}>
            下一页
          </Button>
        </nav>
      )}
    </>
  )
}
