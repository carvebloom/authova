import { DirectorySearch } from '../../shared/components/DirectorySearch'
import { matchesSearch } from '../../shared/utils/search'
import { ConnectionTable } from './ConnectionTable'
import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useProtection } from '../../app/protectionState'
import * as api from '../../api/endpoints'
import { useAsync } from '../../shared/hooks/useAsync'
import { useAppCapabilities } from '../../app/appContext'
import { Button, IconButton } from '../../shared/components/Button'
import { Dialog } from '../../shared/components/Dialog'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { EmptyState, Loading } from '../../shared/components/States'
import { PageHeader } from '../../shared/components/PageHeader'
import { formatTime } from '../../shared/utils/format'
import { providerLabel } from '../../shared/utils/providers'
import type { Connection } from '../../api/types'
import { CreateConnectionForm, type PendingMutation } from './ConnectionCreateForm'
import { EditConnectionForm } from './ConnectionEditForm'

export function ConnectionsTab() {
  const { app, appFresh, reloadApp, canMutate } = useAppCapabilities()
  // 连接列表由后端限定上限（100），不做分页加载
  const list = useAsync(`connections:${app.id}`, (signal) => api.listConnections(app.id, signal))
  // 应用级第三方登录总开关（只读读取）：连接已启用 ∧ 总开关开启 才会出现在终端用户登录页
  const gate = useAsync(`connections:authentication-config:${app.id}`, (signal) =>
    api.getAuthenticationConfig(app.id, signal),
  )
  function refreshConnections() {
    void reloadApp()
    void list.reload()
    void gate.reload()
  }
  const [createOpen, setCreateOpen] = useState(false)
  const [createBusy, setCreateBusy] = useState(false)
  const [editBusy, setEditBusy] = useState(false)
  const [editing, setEditing] = useState<Connection | null>(null)
  const [notice, setNotice] = useState<string | null>(null)
  const [pendingCreate, setPendingCreate] = useState<PendingMutation | null>(null)
  const [pendingEdit, setPendingEdit] = useState<PendingMutation | null>(null)
  useProtection(createBusy || editBusy || pendingCreate !== null || pendingEdit !== null)

  const [query, setQuery] = useState('')
  const connections = list.data?.items ?? []
  const visible = connections.filter((c) =>
    matchesSearch(query, c.name, c.client_id, c.issuer, providerLabel(c.provider_type)),
  )
  // 刷新失败时 useAsync 保留旧数据：旧快照不得作为「当前生效」依据，仅标注为可能过期
  const listStale = list.error !== null && list.data !== null
  const listFresh =
    !list.loading && !list.refreshing && list.error === null && Array.isArray(list.data?.items)
  // 总开关同理：仅采纳最近一次成功读取（加载中/刷新中/失败/形状不符一律按未知处理，不编造状态）
  const gateFresh = !gate.loading && !gate.refreshing && gate.error === null
  const gateValue: unknown = gateFresh ? gate.data?.policy?.federation_enabled : undefined
  const federationGate: boolean | null = typeof gateValue === 'boolean' ? gateValue : null
  // 「登录页生效」派生态需要列表与总开关均为最新成功读取
  const effectiveKnown =
    appFresh &&
    (app.status === 'active' || app.status === 'suspended') &&
    federationGate !== null &&
    listFresh
  // 应用已暂停：登录页与令牌签发不可用，任何连接都不可能出现在登录页（配置仍可查看/编辑）
  const appSuspended = appFresh && app.status === 'suspended'
  const openCreate = () => {
    setNotice(null)
    setCreateOpen(true)
  }

  const listFailed = list.error !== null && list.data === null
  const showEmpty = !list.loading && !listFailed && connections.length === 0

  const staleNotice = listStale ? (
    <div className="notice notice-warn" role="alert">
      <div className="notice-body">
        <p className="notice-title">连接列表刷新失败</p>
        <p className="notice-detail">
          以下为最近一次成功读取的快照，可能已过期；「登录页生效」状态已暂不显示。请重试刷新以核对实际状态。
        </p>
      </div>
      <Button size="sm" onClick={refreshConnections}>
        重试
      </Button>
    </div>
  ) : null

  return (
    <div className="tab-panel">
      <PageHeader
        level={2}
        title="连接"
        sub="上游身份源：标准 OIDC、GitHub、微信、QQ、支付宝网页授权。连接已启用且应用级「第三方登录」开启后，才会出现在用户登录页；读取响应不包含密钥。"
        actions={
          <>
            <IconButton icon="refresh" label="刷新列表" onClick={refreshConnections} />
            {canMutate && !showEmpty ? (
              <Button
                variant="primary"
                icon="plus"
                disabled={createBusy || editBusy}
                onClick={openCreate}
              >
                {pendingCreate ? '处理未确认的创建' : '创建连接'}
              </Button>
            ) : null}
          </>
        }
      />

      {appSuspended ? (
        <div className="notice notice-warn" role="status">
          <div className="notice-body">
            <p className="notice-title">应用已暂停：登录页与令牌签发不可用</p>
            <p className="notice-detail">
              在应用恢复前，任何连接都不会出现在终端用户登录页；连接配置仍可查看与编辑。
            </p>
          </div>
        </div>
      ) : null}

      {federationGate === false && listFresh && connections.some((c) => c.status === 'active') ? (
        <div className="notice notice-info" role="status">
          <div className="notice-body">
            <p className="notice-title">第三方登录总开关已关闭，已启用的连接暂不出现在登录页</p>
            <p className="notice-detail">
              连接的启用状态与应用级「第三方登录」开关共同决定生效：两者同时满足，终端用户才能使用该连接登录。
            </p>
          </div>
          <Link className="btn btn-sm" to={`/apps/${app.id}/settings`}>
            前往配置
          </Link>
        </div>
      ) : null}

      {gate.error ? (
        <p className="field-hint">
          应用登录策略暂时无法读取，连接的「登录页生效」状态暂不显示；以「配置 →
          登录策略」与服务端实际状态为准。
        </p>
      ) : null}

      {pendingCreate ? (
        <div className="notice notice-warn" role="alert">
          <div className="notice-body">
            <p className="notice-title">未确认的创建请求：连接「{pendingCreate.name}」</p>
            <p className="notice-detail">
              提交于 {formatTime(new Date(pendingCreate.at).toISOString())}
              ，结果未知，该连接可能已创建成功。创建连接不支持幂等重试：请先刷新列表核对实际状态；
              核对并确认未生效前，创建表单保持冻结，避免重复配置。
            </p>
          </div>
          <div className="dialog-actions">
            <Button size="sm" onClick={refreshConnections}>
              刷新列表
            </Button>
            <Button size="sm" variant="danger" onClick={() => setPendingCreate(null)}>
              已核对，确认未生效
            </Button>
          </div>
        </div>
      ) : null}

      {pendingEdit ? (
        <div className="notice notice-warn" role="alert">
          <div className="notice-body">
            <p className="notice-title">未确认的更新请求：连接「{pendingEdit.name}」</p>
            <p className="notice-detail">
              提交于 {formatTime(new Date(pendingEdit.at).toISOString())}
              ，结果未知，该更新可能已生效。请刷新列表核对，或重新打开编辑对话框用「重新加载最新配置」
              读回实际状态；核对前该连接的更新表单保持冻结。
            </p>
          </div>
          <div className="dialog-actions">
            <Button size="sm" onClick={refreshConnections}>
              刷新列表
            </Button>
            <Button size="sm" variant="danger" onClick={() => setPendingEdit(null)}>
              已核对，解除冻结
            </Button>
          </div>
        </div>
      ) : null}

      {notice ? (
        <div className="notice notice-ok" role="status">
          <div className="notice-body">
            <p className="notice-title">{notice}</p>
          </div>
        </div>
      ) : null}

      {staleNotice}
      {connections.length > 0 && (
        <DirectorySearch
          label="搜索连接"
          hint="名称、类型、Issuer 或 Client ID"
          value={query}
          change={setQuery}
          shown={visible.length}
          total={connections.length}
          more={false}
        />
      )}

      {list.loading ? (
        <Loading />
      ) : listFailed ? (
        <ErrorNotice error={list.error} onRetry={refreshConnections} />
      ) : showEmpty ? (
        <EmptyState
          title="暂无连接"
          hint={
            canMutate
              ? '创建 OIDC、GitHub、微信、QQ 或支付宝网页授权连接，接入外部身份源。'
              : '该应用还没有配置连接。'
          }
          action={
            canMutate ? (
              <Button
                variant="primary"
                icon="plus"
                disabled={createBusy || editBusy}
                onClick={openCreate}
              >
                {pendingCreate ? '处理未确认的创建' : '创建连接'}
              </Button>
            ) : undefined
          }
        />
      ) : !visible.length ? (
        <EmptyState title="没有匹配的连接" hint="更改关键词或清除筛选。" />
      ) : (
        <ConnectionTable
          connections={visible}
          availability={
            !effectiveKnown
              ? null
              : appSuspended
                ? '未生效：应用已暂停'
                : federationGate
                  ? '登录页可见'
                  : '未生效：第三方登录总开关已关闭'
          }
          canMutate={canMutate}
          isEditBlocked={(conn) => editBusy || (pendingEdit !== null && pendingEdit.id !== conn.id)}
          onEdit={(conn) => {
            setNotice(null)
            setEditing(conn)
          }}
        />
      )}

      <Dialog
        open={createOpen}
        title="创建连接"
        onClose={() => {
          if (!createBusy) setCreateOpen(false)
        }}
        dismissible={!createBusy}
      >
        <CreateConnectionForm
          appId={app.id}
          blocked={pendingCreate !== null}
          onBusy={setCreateBusy}
          onClose={() => {
            if (!createBusy) setCreateOpen(false)
          }}
          onUnknown={(pending) => setPendingCreate(pending)}
          onCreated={() => {
            setCreateOpen(false)
            setPendingCreate(null)
            setNotice('连接已创建；密钥不会在后续读取中返回。')
            refreshConnections()
          }}
        />
      </Dialog>

      {editing ? (
        <Dialog
          open
          title="编辑连接"
          onClose={() => {
            if (!editBusy) setEditing(null)
          }}
          dismissible={!editBusy}
        >
          <EditConnectionForm
            appId={app.id}
            connection={editing}
            pending={pendingEdit}
            onBusy={setEditBusy}
            onClose={() => {
              if (!editBusy) setEditing(null)
            }}
            onUnknown={(pending) => setPendingEdit(pending)}
            onReconciled={() => setPendingEdit(null)}
            onUpdated={(updated) => {
              setEditing(null)
              setPendingEdit((pending) => (pending?.id === updated.id ? null : pending))
              setNotice(`连接「${updated.name}」已更新（配置版本 ${updated.config_version}）。`)
              refreshConnections()
            }}
          />
        </Dialog>
      ) : null}
    </div>
  )
}
