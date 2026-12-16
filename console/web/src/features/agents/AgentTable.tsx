import { Button } from '../../shared/components/Button'
import { StatusBadge } from '../../shared/components/StatusBadge'
import type { useAgentWorkspace } from './useAgentWorkspace'
const when = (seconds: number) => new Date(seconds * 1000).toLocaleString()
type TableProps = Pick<
  ReturnType<typeof useAgentWorkspace>,
  | 'view'
  | 'now'
  | 'agents'
  | 'installations'
  | 'grants'
  | 'setSelected'
  | 'setInstall'
  | 'setAction'
> & { canWrite: boolean }
export function AgentTable({
  canWrite,
  view,
  now,
  agents,
  installations,
  grants,
  setSelected,
  setInstall,
  setAction,
}: TableProps) {
  return (
    <div className="table-scroll">
      <table className="table table-agents">
        <thead>
          <tr>
            <th>{view === 'agents' ? 'Agent' : '身份与范围'}</th>
            <th>{view === 'agents' ? '权限上限' : '资源与权限'}</th>
            <th>状态</th>
            <th>{view === 'agents' ? '凭证策略' : '到期时间'}</th>
            <th>操作</th>
          </tr>
        </thead>
        <tbody>
          {view === 'agents'
            ? agents.items.map((a) => (
                <tr key={a.id}>
                  <td data-label="Agent">
                    <button className="table-link" onClick={() => setSelected(a)}>
                      {a.name}
                    </button>
                    <p className="field-hint">{a.description || '未填写用途说明'}</p>
                    <small>
                      {a.allowed_modes
                        .map((v) => (v === 'delegated' ? '用户委托' : '自主运行'))
                        .join(' / ')}
                    </small>
                  </td>
                  <td data-label="权限上限">
                    {a.allowed_scopes.join(' · ')}
                    <p className="field-hint">{a.allowed_resources.join(' · ')}</p>
                  </td>
                  <td data-label="状态">
                    <StatusBadge status={a.status} />
                  </td>
                  <td data-label="凭证策略">
                    令牌 {a.token_ttl_seconds} 秒
                    <p className="field-hint">
                      授权最长 {Math.round(a.grant_ttl_seconds / 3600)} 小时
                    </p>
                  </td>
                  <td data-label="操作" className="table-actions">
                    {canWrite ? (
                      <>
                        <Button
                          size="sm"
                          disabled={a.status !== 'active'}
                          onClick={() => setInstall(a)}
                        >
                          创建接入
                        </Button>
                        <Button size="sm" onClick={() => setAction({ kind: 'agent', record: a })}>
                          {a.status === 'active' ? '停用' : '启用'}
                        </Button>
                      </>
                    ) : (
                      <Button size="sm" onClick={() => setSelected(a)}>
                        详情
                      </Button>
                    )}
                  </td>
                </tr>
              ))
            : null}
          {view === 'installations'
            ? installations.items.map((i) => (
                <tr key={i.id}>
                  <td data-label="身份与范围">
                    <button className="table-link mono" onClick={() => setSelected(i)}>
                      {i.id}
                    </button>
                    <p className="field-hint">
                      租户 {i.tenant_id || 'App 范围'} · 用户 {i.user_id || '未绑定'}
                    </p>
                    <small>责任人 {i.responsible_party}</small>
                  </td>
                  <td data-label="资源与权限">
                    {i.resource}
                    <p className="field-hint">{i.allowed_scopes.join(' · ')}</p>
                  </td>
                  <td data-label="状态">
                    <StatusBadge status={i.status} />
                  </td>
                  <td data-label="到期时间">
                    <time title={String(i.expires_at)}>{when(i.expires_at)}</time>
                  </td>
                  <td data-label="操作" className="table-actions">
                    {canWrite ? (
                      <>
                        <Button
                          size="sm"
                          onClick={() => setAction({ kind: 'installation', record: i })}
                        >
                          {i.status === 'active' ? '停用' : '启用'}
                        </Button>
                        {i.allowed_modes.includes('autonomous') ? (
                          <Button
                            size="sm"
                            disabled={i.status !== 'active' || i.expires_at <= now}
                            onClick={() => setAction({ kind: 'renew', record: i })}
                          >
                            更新自主授权
                          </Button>
                        ) : null}
                      </>
                    ) : null}
                  </td>
                </tr>
              ))
            : null}
          {view === 'grants'
            ? grants.items.map((g) => (
                <tr key={g.id}>
                  <td data-label="身份与范围">
                    <button className="table-link mono" onClick={() => setSelected(g)}>
                      {g.id}
                    </button>
                    <p className="field-hint">
                      {g.mode === 'delegated' ? `代表用户 ${g.user_id}` : '自主运行'} · 租户{' '}
                      {g.tenant_id || 'App 范围'}
                    </p>
                  </td>
                  <td data-label="资源与权限">
                    {g.resource}
                    <p className="field-hint">{g.scopes.join(' · ')}</p>
                  </td>
                  <td data-label="状态">
                    <StatusBadge status={g.status} />
                    {g.status === 'active' && g.expires_at <= now ? <small>已到期</small> : null}
                  </td>
                  <td data-label="到期时间">
                    <time title={String(g.expires_at)}>{when(g.expires_at)}</time>
                  </td>
                  <td data-label="操作">
                    {canWrite ? (
                      <Button
                        size="sm"
                        variant="danger"
                        disabled={g.status !== 'active' || g.expires_at <= now}
                        onClick={() => setAction({ kind: 'grant', record: g })}
                      >
                        撤销授权
                      </Button>
                    ) : null}
                  </td>
                </tr>
              ))
            : null}
        </tbody>
      </table>
    </div>
  )
}
