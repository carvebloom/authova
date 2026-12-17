import { apiFetch } from './client'
import type {
  AuthenticationConfig,
  AuthenticationPolicyPatch,
  Connection,
  ConnectionInput,
  ConnectionPatch,
  ListResponse,
} from './types'
import { unknownAcknowledgement } from './endpointShared'

// ---- 连接 ----

// The management API returns all connections within the app quota in one response.
export function listConnections(appId: string, signal?: AbortSignal) {
  return apiFetch<ListResponse<Connection>>(`/apps/${encodeURIComponent(appId)}/connections`, {
    signal,
  })
}

/** 创建连接（201）。无幂等支持：结果未知时不允许盲目重试，须先核对列表。 */
export function createConnection(appId: string, input: ConnectionInput) {
  return apiFetch<Connection>(`/apps/${encodeURIComponent(appId)}/connections`, {
    method: 'POST',
    body: input,
  })
}

export function getConnection(appId: string, connectionId: string) {
  return apiFetch<Connection>(
    `/apps/${encodeURIComponent(appId)}/connections/${encodeURIComponent(connectionId)}`,
  )
}

/** 更新名称/状态或轮换密钥；config_version 过期返回 409，须重新读取最新配置后再提交 */
export function updateConnection(appId: string, connectionId: string, patch: ConnectionPatch) {
  return apiFetch<Connection>(
    `/apps/${encodeURIComponent(appId)}/connections/${encodeURIComponent(connectionId)}`,
    { method: 'PATCH', body: patch },
  )
}

/** 登录方式部署就绪状态与联邦回调地址；部署级密钥（如 AUTHOVA_SMS_URL/TOKEN）不经由控制台收集 */
export function getAuthenticationConfig(appId: string, signal?: AbortSignal) {
  return apiFetch<AuthenticationConfig>(
    `/apps/${encodeURIComponent(appId)}/authentication-config`,
    { signal },
  )
}

/**
 * 更新登录策略（完整七个开关 + config_version 乐观锁 + reason）。
 * 策略由服务端强制执行，本控制台不提供任何绕过；409/结果未知须读回权威状态后重新编辑。
 */
export async function updateAuthenticationPolicy(appId: string, patch: AuthenticationPolicyPatch) {
  const value = await apiFetch<unknown>(
    `/apps/${encodeURIComponent(appId)}/authentication-config`,
    { method: 'PATCH', body: patch },
  )
  const data = value as AuthenticationConfig | null
  if (
    !data ||
    data.config_version !== patch.config_version + 1 ||
    !data.policy ||
    Object.entries(patch.policy).some(
      ([key, value]) => data.policy?.[key as keyof typeof data.policy] !== value,
    )
  )
    unknownAcknowledgement()
  return data
}
