import { useAppCapabilities } from '../../app/appContext'
import { Button } from '../../shared/components/Button'
import { PageHeader } from '../../shared/components/PageHeader'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { AgentTable } from './AgentTable'
import { CopyButton } from '../../shared/components/CopyButton'
import { SecretPanel } from '../../shared/components/SecretPanel'
import { TextField } from '../../shared/components/Field'
import { LoadMore } from '../../shared/components/LoadMore'
import { AgentCreateDialog, InstallationCreateDialog } from './AgentCreateForms'
import { AgentActionDialog } from './AgentActionDialog'
import { useAgentWorkspace, type View } from './useAgentWorkspace'

export function AgentsTab() {
  const { app, session } = useAppCapabilities()
  return (
    <AgentWorkspace
      key={app.id}
      appId={app.id}
      issuer={app.issuer}
      canReadPrivate={Boolean(
        session.operator && (session.isAppScoped || session.operator.role !== 'auditor'),
      )}
      canWrite={
        session.operator?.role === 'owner' &&
        (!session.isAppScoped || session.operator.app_id === app.id)
      }
    />
  )
}
function AgentWorkspace({
  appId,
  issuer,
  canWrite,
  canReadPrivate,
}: {
  appId: string
  issuer: string
  canWrite: boolean
  canReadPrivate: boolean
}) {
  const {
    view,
    setView,
    now,
    setQuery,
    draft,
    setDraft,
    create,
    setCreate,
    install,
    setInstall,
    action,
    setAction,
    secret,
    setSecret,
    notice,
    setNotice,
    selected,
    setSelected,
    agents,
    installations,
    grants,
    list,
    closeCreate,
    created,
    done,
  } = useAgentWorkspace(appId, canReadPrivate)
  const tabs: { key: View; label: string }[] = [
    { key: 'agents', label: 'Agent' },
    { key: 'installations', label: '接入记录' },
    { key: 'grants', label: '授权记录' },
  ]
  return (
    <div className="tab-panel">
      <PageHeader
        level={2}
        title="Agent 访问"
        sub="管理此 App 的 Agent、接入范围和用户委托。业务 API 继续校验具体数据权限。"
        actions={
          <>
            {canWrite && view === 'agents' ? (
              <Button variant="primary" onClick={() => setCreate(true)}>
                注册 Agent
              </Button>
            ) : null}
            <Button
              onClick={() => {
                setSelected(null)
                void list.reload()
              }}
            >
              刷新列表
            </Button>
          </>
        }
      />
      <div className="toolbar agent-views" role="group" aria-label="Agent 管理视图">
        {tabs
          .filter((tab) => canReadPrivate || tab.key === 'agents')
          .map((tab) => (
            <Button
              key={tab.key}
              aria-pressed={view === tab.key}
              variant={view === tab.key ? 'primary' : 'ghost'}
              onClick={() => {
                setView(tab.key)
                setSelected(null)
                setNotice('')
              }}
            >
              {tab.label}
            </Button>
          ))}
      </div>
      {!canWrite ? (
        <p className="field-hint">
          {canReadPrivate
            ? '当前账号可查看，只有 owner 可以管理 Agent 接入和授权。'
            : '平台审计员仅可查看 Agent 元数据，接入与授权中的用户信息不对该角色开放。'}
        </p>
      ) : null}
      {notice ? (
        <p className="notice notice-ok" role="status">
          {notice}
        </p>
      ) : null}
      {view !== 'agents' ? (
        <form
          className="toolbar agent-filters"
          aria-label="筛选 Agent 记录"
          onSubmit={(e) => {
            e.preventDefault()
            setQuery({ ...draft })
            setSelected(null)
          }}
        >
          <TextField
            label="Agent ID"
            value={draft.agent_id}
            maxLength={36}
            onChange={(e) => setDraft({ ...draft, agent_id: e.target.value.trim() })}
          />
          <TextField
            label="租户标识"
            value={draft.tenant_id}
            maxLength={128}
            onChange={(e) => setDraft({ ...draft, tenant_id: e.target.value.trim() })}
          />
          <TextField
            label="用户 ID"
            value={draft.user_id}
            maxLength={36}
            onChange={(e) => setDraft({ ...draft, user_id: e.target.value.trim() })}
          />
          <Button type="submit">筛选</Button>
        </form>
      ) : null}
      {view === 'grants' ? (
        <p className="field-hint">
          用户委托由真实 OAuth 登录和确认授权产生。自主运行授权在创建相应接入时产生，可单独撤销。
        </p>
      ) : null}
      {view === 'installations' ? (
        <p className="field-hint">
          在 Agent 列表选择「创建接入」。租户级用户委托需要由可信业务系统核实并绑定具体用户。
        </p>
      ) : null}
      {list.error ? (
        <ErrorNotice
          error={list.error}
          onRetry={() => {
            void list.reload()
          }}
        />
      ) : null}
      {list.loading ? (
        <Loading />
      ) : !list.error && list.items.length === 0 ? (
        <div className="empty">
          <p className="empty-title">
            暂无{view === 'agents' ? ' Agent' : view === 'installations' ? '接入记录' : '授权记录'}
          </p>
          <p className="empty-hint">
            {view === 'agents'
              ? '注册 Agent 后，创建具体接入，再由用户确认委托或管理员授予自主运行权限。'
              : '调整筛选条件，或完成接入和授权流程后重新读取。'}
          </p>
        </div>
      ) : null}
      {!list.loading && list.items.length > 0 ? (
        <AgentTable
          canWrite={canWrite}
          view={view}
          now={now}
          agents={agents}
          installations={installations}
          grants={grants}
          setSelected={setSelected}
          setInstall={setInstall}
          setAction={setAction}
        />
      ) : null}
      {list.loadMoreError ? <ErrorNotice error={list.loadMoreError} /> : null}
      <LoadMore
        nextCursor={list.nextCursor}
        loading={list.loadingMore}
        onLoadMore={list.loadMore}
      />
      {selected ? (
        <section className="panel section-gap" aria-label="记录详情">
          <PageHeader
            level={2}
            title="记录详情"
            actions={<Button onClick={() => setSelected(null)}>收起</Button>}
          />
          <dl className="detail-grid">
            {Object.entries(selected).map(([key, value]) => (
              <div className="detail-item" key={key}>
                <dt>{key}</dt>
                <dd className="mono">
                  {Array.isArray(value) ? value.join(' · ') : String(value)}
                  {key === 'client_id' || key === 'id' ? (
                    <CopyButton value={String(value)} label="复制" />
                  ) : null}
                </dd>
              </div>
            ))}
          </dl>
          {'allowed_resources' in selected ? (
            <p className="field-hint">
              授权端点：{issuer}/authorize · 委托请求须指定 installation_id、resource 与 S256 PKCE。
            </p>
          ) : null}
        </section>
      ) : null}
      {create ? <AgentCreateDialog appId={appId} onDone={created} onClose={closeCreate} /> : null}
      {install ? (
        <InstallationCreateDialog
          appId={appId}
          agent={install}
          onDone={() => {
            setInstall(null)
            setNotice('接入已创建。请在接入记录中核对状态。')
          }}
          onClose={() => setInstall(null)}
        />
      ) : null}
      {action ? (
        <AgentActionDialog
          appId={appId}
          action={action}
          onDone={done}
          onClose={() => {
            setAction(null)
            void list.reload()
          }}
        />
      ) : null}
      {secret?.client_secret ? (
        <SecretPanel
          title="保存 Agent 客户端密钥"
          description={`Client ID：${secret.agent.client_id}。密钥只在本次确认响应中显示，请交给可信 Agent 服务端保管。`}
          secret={secret.client_secret}
          confirmLabel="已安全保存"
          onClose={() => setSecret(null)}
        />
      ) : null}
    </div>
  )
}
