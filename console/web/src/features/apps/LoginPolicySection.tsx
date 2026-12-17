import * as api from '../../api/endpoints'
import type { AuthenticationConfig, Connection } from '../../api/types'
import { useAsync } from '../../shared/hooks/useAsync'
import { ErrorNotice } from '../../shared/components/ErrorNotice'
import { Loading } from '../../shared/components/States'
import { POLICY_FIELDS, policyLabel, readinessOf } from './loginFields'
import { MethodSummaryRow, ReadinessItems } from './loginReadiness'
import { PolicyForm } from './PolicyForm'

function useActiveConnectionCount(appId: string) {
  const connections = useAsync(`policy-connections:${appId}`, (signal) =>
    api.listConnections(appId, signal),
  )
  const fresh = !connections.loading && !connections.refreshing && connections.error === null
  const items: Connection[] | null =
    fresh && Array.isArray(connections.data?.items) ? connections.data.items : null
  const activeCount = items === null ? null : items.filter((c) => c.status === 'active').length
  return {
    activeCount,
    error: connections.error,
    reload: connections.reload,
  }
}

/**
 * 登录策略（authentication-config policy）：
 * - 写权限仅平台 owner/admin 或 App owner（canWrite），其余角色只读；
 * - 提交完整七个开关 + config_version 乐观锁 + reason（入审计）；
 * - 409 / 结果未知冻结表单，必须权威读回后重新编辑；不自动重试；
 * - 策略由服务端强制执行，界面不提供绕过。
 */
export function LoginPolicySection({ appId, canWrite }: { appId: string; canWrite: boolean }) {
  const config = useAsync(`authentication-config:${appId}`, (signal) =>
    api.getAuthenticationConfig(appId, signal),
  )
  const {
    activeCount,
    error: connectionsError,
    reload: reloadConnections,
  } = useActiveConnectionCount(appId)

  return (
    <section className="panel panel-narrow section-gap" aria-label="登录策略">
      <h3 className="panel-title">登录策略</h3>
      {config.loading ? (
        <Loading label="正在加载登录策略…" />
      ) : config.error || !config.data ? (
        <ErrorNotice error={config.error} onRetry={config.reload} />
      ) : canWrite ? (
        <PolicyForm
          appId={appId}
          initial={config.data}
          activeCount={activeCount}
          connectionsError={connectionsError}
          onRetryConnections={reloadConnections}
        />
      ) : (
        <PolicyReadOnly config={config.data} activeCount={activeCount} />
      )}
    </section>
  )
}

function PolicyReadOnly({
  config,
  activeCount,
}: {
  config: AuthenticationConfig
  activeCount: number | null
}) {
  const readiness = readinessOf(config)
  return (
    <>
      <div className="method-summary">
        <MethodSummaryRow
          label="当前配置"
          policy={config.policy}
          readiness={readiness}
          activeConnections={activeCount}
        />
      </div>
      <dl className="detail-grid section-gap">
        {POLICY_FIELDS.map((field) => (
          <div className="detail-item" key={field.key}>
            <dt>{field.label}</dt>
            <dd>{policyLabel(config.policy[field.key])}</dd>
          </div>
        ))}
      </dl>
      <details className="settings-details">
        <summary>部署就绪状态（只读）</summary>
        <dl className="detail-grid">
          <ReadinessItems config={config} />
        </dl>
        <p className="field-hint">
          就绪仅表示部署配置存在（如短信所需的 AUTHOVA_SMS_URL/TOKEN
          已设置），不代表供应商通道已验通。
        </p>
      </details>
      <p className="field-hint section-gap">
        策略仅约束本应用的终端用户登录，由服务端强制执行；部署就绪状态与策略相互独立。当前账号对登录策略为只读，如需变更请联系拥有者。
      </p>
    </>
  )
}
